// Package server exposes the web UI, the native JSON API and the
// ListenBrainz compatible API.
package server

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/backup"
	"musicdiary/internal/diary"
	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
	"musicdiary/internal/video"
)

type Server struct {
	video   *video.Module
	modules []string
	feeds   map[string]diary.Feed
	st      *store.Store
	enr     *enrich.Enricher
	imp     *importer.Manager
	rel     *relay.Relay
	bak     *backup.Manager
	static  fs.FS
	version string
	tmpDir  string
	mux     *http.ServeMux

	cacheMu sync.Mutex
	cache   map[string]cached

	badgeMu    sync.Mutex
	badgeCache map[string]cachedBadge

	loginLim loginLimiter

	assetOnce sync.Once
	assetVer  string
}

type cached struct {
	ver  int64
	body []byte
}

type cachedBadge struct {
	ver  int64
	exp  int64
	body []byte
}

func New(st *store.Store, enr *enrich.Enricher, imp *importer.Manager, rel *relay.Relay, bak *backup.Manager, static fs.FS, version, tmpDir, modules string) (*Server, error) {
	s := &Server{st: st, enr: enr, imp: imp, rel: rel, bak: bak, static: static, version: version, tmpDir: tmpDir, mux: http.NewServeMux(), cache: map[string]cached{}, badgeCache: map[string]cachedBadge{}}
	s.routes()
	if err := s.mount(modules); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	start := time.Now()
	hdr := w.Header()
	hdr.Set("X-Content-Type-Options", "nosniff")
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Referrer-Policy", "same-origin")
	sw := &statusWriter{ResponseWriter: w, status: 200}
	var h http.Handler = s.mux
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && !strings.HasPrefix(r.URL.Path, "/img/") {
		h = gzipHandler(h)
	}
	h.ServeHTTP(sw, r)
	if sw.status >= 500 || (strings.HasPrefix(r.URL.Path, "/1/") && r.Method == "POST" && sw.status >= 400) {
		log.Printf("%s %s -> %d (%s)", r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond))
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int)           { w.status = c; w.ResponseWriter.WriteHeader(c) }
func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// ---- gzip ------------------------------------------------------------------

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed); return w }}

type gzipWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	started bool
	skip    bool
}

func (g *gzipWriter) WriteHeader(code int) {
	if !g.started {
		g.started = true
		h := g.Header()
		ct := h.Get("Content-Type")
		if code == 204 || code == 304 || h.Get("Content-Encoding") != "" || strings.HasPrefix(ct, "image/") || ct == "application/zip" || ct == "application/gzip" {
			g.skip = true
		} else {
			h.Del("Content-Length")
			h.Set("Content-Encoding", "gzip")
			h.Add("Vary", "Accept-Encoding")
		}
	}
	g.ResponseWriter.WriteHeader(code)
}

func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.started {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.WriteHeader(200)
	}
	if g.skip {
		return g.ResponseWriter.Write(b)
	}
	return g.gz.Write(b)
}

func (g *gzipWriter) Flush() {
	if !g.skip && g.started {
		g.gz.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func gzipHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gz := gzPool.Get().(*gzip.Writer)
		gz.Reset(w)
		gw := &gzipWriter{ResponseWriter: w, gz: gz}
		next.ServeHTTP(gw, r)
		if gw.started && !gw.skip {
			gz.Close()
		}
		gzPool.Put(gz)
	})
}

// ---- helpers ---------------------------------------------------------------

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.Encode(v)
}

func apiError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"code": code, "error": msg})
}

func serverError(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		apiError(w, 404, "not found")
		return
	}
	log.Printf("error: %v", err)
	apiError(w, 500, "internal server error")
}

func qInt(r *http.Request, k string, def int64) int64 {
	if v := r.URL.Query().Get(k); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			return n
		}
	}
	return def
}

func pathID(r *http.Request) (int64, bool) {
	n, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return n, err == nil && n > 0
}

func decodeBody(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(v)
}

// cachedJSON serves a JSON response from cache while the data version is
// unchanged. Keys include the target user id and current date in their timezone
// so users never share cached responses and rolling ranges stay correct.
func (s *Server) cachedJSON(w http.ResponseWriter, r *http.Request, fn func() (any, error)) {
	ver := s.st.Version()
	u := targetFrom(r)
	var uid int64
	loc := s.st.Location()
	if u != nil {
		uid = u.ID
		loc = s.st.UserLocation(uid)
	}
	key := strconv.FormatInt(uid, 10) + ":" + r.URL.Path + "?" + r.URL.RawQuery + "@" + time.Now().In(loc).Format("2006-01-02")
	s.cacheMu.Lock()
	c, ok := s.cache[key]
	s.cacheMu.Unlock()
	if ok && c.ver == ver {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Cache", "hit")
		w.Write(c.body)
		return
	}
	v, err := fn()
	if err != nil {
		var re rangeError
		if errors.As(err, &re) {
			apiError(w, 400, err.Error())
			return
		}
		serverError(w, err)
		return
	}
	body, _ := json.Marshal(v)
	body = append(body, '\n')
	s.cacheMu.Lock()
	if len(s.cache) > 1000 {
		s.cache = map[string]cached{}
	}
	s.cache[key] = cached{ver, body}
	s.cacheMu.Unlock()
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Write(body)
}

type rangeError struct{ error }

func (s *Server) rangeFrom(r *http.Request) (store.Range, error) {
	q := r.URL.Query()
	var uid int64
	if u := targetFrom(r); u != nil {
		uid = u.ID
	}
	rg, err := s.st.ParseRange(uid, q.Get("period"), q.Get("date"), q.Get("from"), q.Get("to"))
	if err != nil {
		return rg, rangeError{err}
	}
	return rg, nil
}

// ---- static ----------------------------------------------------------------

func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	if p != "" && !strings.HasSuffix(p, "/") {
		if f, err := s.static.Open(p); err == nil {
			st, _ := f.Stat()
			f.Close()
			if st != nil && !st.IsDir() {
				w.Header().Set("Cache-Control", "public, max-age=300")
				http.ServeFileFS(w, r, s.static, p)
				return
			}
		}
	}
	// SPA fallback
	b, err := fs.ReadFile(s.static, "index.html")
	if err != nil {
		http.Error(w, "ui missing", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	doc := strings.ReplaceAll(string(b), "{{VERSION}}", s.assetVersion())
	doc = strings.ReplaceAll(doc, "{{BODY_CLASS}}", s.initialBodyClass(r))
	w.Write([]byte(doc))
}

func (s *Server) initialBodyClass(r *http.Request) string {
	if s.st == nil {
		return ""
	}
	actor, _ := s.resolveActor(r)
	p := strings.TrimRight(r.URL.Path, "/")
	if p == "" {
		p = "/"
	}
	if p == "/login" && actor == nil {
		return "no-auth no-read no-search"
	}
	var target *store.User
	if strings.HasPrefix(p, "/u/") {
		rest := strings.TrimPrefix(p, "/u/")
		name, page, _ := strings.Cut(rest, "/")
		if decoded, err := url.PathUnescape(name); err == nil {
			name = decoded
		}
		if page == "video" || strings.HasPrefix(page, "video/") {
			if s.video != nil {
				target = s.video.PublicUser(name)
			}
		} else if u, err := s.st.UserByUsername(strings.TrimSpace(name)); err == nil && (u.Public || (actor != nil && actor.ID == u.ID)) {
			target = u
		}
	} else if actor != nil {
		target = actor
	}
	var cls []string
	if actor == nil {
		cls = append(cls, "no-auth")
	}
	if actor == nil && target == nil {
		cls = append(cls, "no-read")
	}
	if target == nil {
		cls = append(cls, "no-search")
	}
	return strings.Join(cls, " ")
}

// assetVersion is a hash of the embedded scripts and styles, so a new
// build busts browser caches even when the version number stays the same.
func (s *Server) assetVersion() string {
	s.assetOnce.Do(func() {
		h := fnv.New64a()
		for _, f := range []string{"app.js", "theme.js", "style.css", "entries.js", "diary.js", "reports.js", "music.js", "video.js", "video-reports.js", "video-public.js", "video-pages.js", "video-progress.js", "video.css"} {
			b, _ := fs.ReadFile(s.static, f)
			h.Write(b)
		}
		s.assetVer = strconv.FormatUint(h.Sum64(), 36)
	})
	return s.assetVer
}
