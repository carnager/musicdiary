package server

import (
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/importer"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
)

var wikiLangRe = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)

func validateHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func normalizeRelayURL(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if u == "" {
		u = relay.DefaultURL
	}
	return strings.TrimSuffix(u, "/1")
}

func (s *Server) routes() {
	m := s.mux
	// session
	m.HandleFunc("GET /api/me", s.handleMe)
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/logout", s.handleLogout)

	// listens
	m.HandleFunc("GET /api/listens", s.read(s.handleListens))
	m.HandleFunc("POST /api/listens", s.write(s.handleAddListens))
	m.HandleFunc("DELETE /api/listens/{id}", s.write(s.handleDeleteListen))
	m.HandleFunc("GET /api/now-playing", s.read(s.handleNowPlaying))
	m.HandleFunc("POST /api/now-playing", s.write(s.handleSetNowPlaying))

	// stats
	m.HandleFunc("GET /api/stats/overview", s.read(s.handleOverview))
	m.HandleFunc("GET /api/stats/top/{kind}", s.read(s.handleTop))
	m.HandleFunc("GET /api/stats/timeline", s.read(s.handleTimeline))
	m.HandleFunc("GET /api/stats/clock", s.read(s.handleClock))
	m.HandleFunc("GET /api/stats/discoveries", s.read(s.handleDiscoveries))
	m.HandleFunc("GET /api/stats/insights", s.read(s.handleInsights))
	m.HandleFunc("GET /api/stats/milestones", s.read(s.handleMilestones))
	m.HandleFunc("GET /api/tags/{tag}", s.read(s.handleTag))
	m.HandleFunc("GET /api/export", s.read(s.handleExport))

	// artists, albums, tracks
	m.HandleFunc("GET /api/artists/{id}", s.read(s.handleArtist))
	m.HandleFunc("GET /api/artists/{id}/tracks", s.read(s.handleArtistTracks))
	m.HandleFunc("GET /api/albums/{id}", s.read(s.handleAlbum))
	m.HandleFunc("GET /api/tracks/{id}", s.read(s.handleTrack))
	m.HandleFunc("POST /api/artists/{id}/refresh", s.write(s.handleRefresh("artist")))
	m.HandleFunc("POST /api/albums/{id}/refresh", s.write(s.handleRefresh("album")))
	m.HandleFunc("GET /api/search", s.read(s.handleSearch))

	// loved
	m.HandleFunc("GET /api/loved", s.read(s.handleLoved))
	m.HandleFunc("PUT /api/tracks/{id}/love", s.write(s.handleLove(true)))
	m.HandleFunc("DELETE /api/tracks/{id}/love", s.write(s.handleLove(false)))

	// imports
	m.HandleFunc("GET /api/imports", s.admin(s.handleJobs))
	m.HandleFunc("POST /api/imports/lastfm", s.admin(s.handleImportLastFM))
	m.HandleFunc("POST /api/imports/listenbrainz", s.admin(s.handleImportLB))
	m.HandleFunc("POST /api/imports/file", s.admin(s.handleImportFile))
	m.HandleFunc("DELETE /api/imports/{id}", s.admin(s.handleCancelImport))

	// settings
	m.HandleFunc("GET /api/settings", s.admin(s.handleSettings))
	m.HandleFunc("PUT /api/settings", s.admin(s.handleSaveSettings))
	m.HandleFunc("GET /api/tokens", s.admin(s.handleTokens))
	m.HandleFunc("POST /api/tokens", s.admin(s.handleCreateToken))
	m.HandleFunc("DELETE /api/tokens/{token}", s.admin(s.handleDeleteToken))
	m.HandleFunc("GET /api/enrich", s.read(s.handleEnrichStatus))
	m.HandleFunc("POST /api/enrich/retry", s.admin(s.handleEnrichRetry))
	m.HandleFunc("GET /api/relay", s.admin(s.handleRelayStatus))
	m.HandleFunc("POST /api/relay/test", s.admin(s.handleRelayTest))
	m.HandleFunc("POST /api/relay/retry", s.admin(s.handleRelayRetry))
	m.HandleFunc("DELETE /api/relay/queue", s.admin(s.handleRelayClear))

	// images
	m.HandleFunc("GET /img/{kind}/{id}", s.read(s.handleImage))

	s.lbRoutes()
	m.HandleFunc("GET /", s.serveStatic)
}

func (s *Server) username() string {
	if u := s.st.Setting("username"); u != "" {
		return u
	}
	return "me"
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	canRead := s.canRead(r)
	out := map[string]any{
		"password_set":  s.passwordSet(),
		"public":        s.isPublic(),
		"authenticated": s.authed(r),
		"can_read":      canRead,
	}
	if canRead {
		n, _ := s.st.ListenCount(r.Context())
		out["username"] = s.username()
		out["version"] = s.version
		out["listens"] = n
		out["timezone"] = s.st.Location().String()
	}
	writeJSON(w, 200, out)
}

// ---- listens ---------------------------------------------------------------

func (s *Server) handleListens(w http.ResponseWriter, r *http.Request) {
	after := qInt(r, "after", 0)
	afterID := qInt(r, "after_id", 0)
	before := qInt(r, "before", 0)
	beforeID := qInt(r, "before_id", 0)
	limit := int(qInt(r, "limit", 50))
	if limit < 1 || limit > 1000 {
		limit = 50
	}
	q := store.ListenQuery{
		ArtistID: qInt(r, "artist_id", 0),
		AlbumID:  qInt(r, "album_id", 0),
		TrackID:  qInt(r, "track_id", 0),
		Limit:    limit + 1,
	}
	switch r.URL.Query().Get("order") {
	case "", "desc":
	case "asc":
		q.Ascending = true
	default:
		apiError(w, 400, "order must be asc or desc")
		return
	}
	if after > 0 {
		if afterID > 0 {
			q.CursorAfter, q.CursorAfterID = after, afterID
		} else {
			q.Min = after
		}
	}
	if before > 0 {
		if beforeID > 0 {
			q.CursorBefore, q.CursorBeforeID = before, beforeID
		} else {
			q.Max = before
		}
	}
	loc := s.st.Location()
	if from := strings.TrimSpace(r.URL.Query().Get("from")); from != "" {
		t, err := time.ParseInLocation("2006-01-02", from, loc)
		if err != nil {
			apiError(w, 400, "bad from date (expected YYYY-MM-DD)")
			return
		}
		if ts := t.Unix(); ts > q.Min {
			q.Min = ts
		}
	}
	if to := strings.TrimSpace(r.URL.Query().Get("to")); to != "" {
		t, err := time.ParseInLocation("2006-01-02", to, loc)
		if err != nil {
			apiError(w, 400, "bad to date (expected YYYY-MM-DD)")
			return
		}
		end := t.AddDate(0, 0, 1).Unix()
		if q.Max == 0 || end < q.Max {
			q.Max = end
		}
	}

	out := map[string]any{}
	if q.ArtistID > 0 {
		a, err := s.st.Artist(r.Context(), q.ArtistID)
		if err != nil {
			serverError(w, err)
			return
		}
		a.Info = nil
		out["artist"] = a
	}
	if q.AlbumID > 0 {
		al, err := s.st.Album(r.Context(), q.AlbumID)
		if err != nil {
			serverError(w, err)
			return
		}
		al.Info = nil
		out["album"] = al
	}
	if q.TrackID > 0 {
		tr, err := s.st.Track(r.Context(), q.TrackID)
		if err != nil {
			serverError(w, err)
			return
		}
		out["track"] = tr
	}

	ls, err := s.st.Listens(r.Context(), q)
	if err != nil {
		serverError(w, err)
		return
	}
	hasMore := len(ls) > limit
	if hasMore {
		ls = ls[:limit]
	}
	total, err := s.st.CountListens(r.Context(), q)
	if err != nil {
		serverError(w, err)
		return
	}
	out["listens"] = ls
	out["total"] = total
	out["has_more"] = hasMore
	writeJSON(w, 200, out)
}

func (s *Server) handleAddListens(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		apiError(w, 400, "bad body")
		return
	}
	var ins []store.ListenInput
	if t := strings.TrimSpace(string(body)); strings.HasPrefix(t, "[") {
		err = json.Unmarshal(body, &ins)
	} else {
		var one store.ListenInput
		err = json.Unmarshal(body, &one)
		ins = []store.ListenInput{one}
	}
	if err != nil {
		apiError(w, 400, "invalid JSON: "+err.Error())
		return
	}
	for i := range ins {
		ins[i].Source = "api"
		if err := ins[i].Clean(); err != nil {
			apiError(w, 400, fmt.Sprintf("listen %d: %v", i, err))
			return
		}
	}
	n, err := s.st.AddListens(r.Context(), ins)
	if err != nil {
		serverError(w, err)
		return
	}
	s.st.SettleNowPlaying(r.Context(), ins)
	rl := make([]relay.Listen, len(ins))
	for i, in := range ins {
		rl[i] = relay.FromInput(in)
	}
	s.rel.Enqueue(r.Context(), rl)
	s.enr.Wake()
	writeJSON(w, 200, map[string]any{"accepted": n, "duplicates": len(ins) - n})
}

func (s *Server) handleDeleteListen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	found, err := s.st.DeleteListen(r.Context(), id)
	if err != nil {
		serverError(w, err)
		return
	}
	if !found {
		apiError(w, 404, "not found")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleNowPlaying(w http.ResponseWriter, r *http.Request) {
	np, err := s.st.NowPlaying(r.Context())
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"playing": np})
}

func (s *Server) handleSetNowPlaying(w http.ResponseWriter, r *http.Request) {
	var in store.ListenInput
	if err := decodeBody(r, &in); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	if err := s.st.SetNowPlaying(r.Context(), in); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	s.rel.NowPlaying(relay.FromInput(in).TrackMetadata)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---- stats -----------------------------------------------------------------

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		return s.st.Overview(r.Context(), rg)
	})
}

func (s *Server) handleTop(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	if kind != "artists" && kind != "albums" && kind != "tracks" {
		apiError(w, 404, "kind must be artists, albums or tracks")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 10))
		if limit < 1 || limit > 500 {
			limit = 10
		}
		offset := int(qInt(r, "offset", 0))
		if offset < 0 {
			offset = 0
		}
		return s.st.Top(r.Context(), kind, rg, limit, offset)
	})
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		unit := r.URL.Query().Get("unit")
		switch unit {
		case "", "hour", "day", "week", "month", "year":
		default:
			return nil, rangeError{fmt.Errorf("bad unit")}
		}
		tl, err := s.st.Timeline(r.Context(), rg, unit, "", 0)
		if errors.Is(err, store.ErrRangeTooLarge) {
			return nil, rangeError{err}
		}
		return tl, err
	})
}

func (s *Server) handleClock(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		return s.st.Clock(r.Context(), rg)
	})
}

func (s *Server) handleDiscoveries(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 24))
		if limit < 1 || limit > 200 {
			limit = 24
		}
		d, err := s.st.Discoveries(r.Context(), rg, limit)
		if errors.Is(err, store.ErrRangeTooLarge) {
			return nil, rangeError{err}
		}
		return d, err
	})
}

func (s *Server) rangeFromDefault(r *http.Request, def string) (store.Range, error) {
	q := r.URL.Query()
	period := q.Get("period")
	if period == "" {
		period = def
	}
	rg, err := s.st.ParseRange(period, q.Get("date"), q.Get("from"), q.Get("to"))
	if err != nil {
		return rg, rangeError{err}
	}
	return rg, nil
}

func (s *Server) entityRangeFrom(r *http.Request) (*store.Range, error) {
	p := r.URL.Query().Get("period")
	if p == "" || p == "all" {
		return nil, nil
	}
	rg, err := s.rangeFrom(r)
	if err != nil {
		return nil, err
	}
	return &rg, nil
}

func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFromDefault(r, "all")
		if err != nil {
			return nil, err
		}
		return s.st.Insights(r.Context(), rg)
	})
}

func (s *Server) handleMilestones(w http.ResponseWriter, r *http.Request) {
	s.cachedJSON(w, r, func() (any, error) {
		return s.st.Milestones(r.Context())
	})
}

func (s *Server) handleTag(w http.ResponseWriter, r *http.Request) {
	tag := strings.TrimSpace(r.PathValue("tag"))
	if tag == "" {
		apiError(w, 400, "missing tag")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFromDefault(r, "all")
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 30))
		if limit < 1 || limit > 200 {
			limit = 30
		}
		return s.st.TagDetail(r.Context(), tag, rg, limit)
	})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "jsonl"
	}
	if format != "jsonl" && format != "csv" {
		apiError(w, 400, "format must be jsonl or csv")
		return
	}
	q := store.ListenQuery{
		ArtistID: qInt(r, "artist_id", 0),
		AlbumID:  qInt(r, "album_id", 0),
		TrackID:  qInt(r, "track_id", 0),
	}
	switch r.URL.Query().Get("order") {
	case "", "desc":
	case "asc":
		q.Ascending = true
	default:
		apiError(w, 400, "order must be asc or desc")
		return
	}
	loc := s.st.Location()
	if from := strings.TrimSpace(r.URL.Query().Get("from")); from != "" {
		t, err := time.ParseInLocation("2006-01-02", from, loc)
		if err != nil {
			apiError(w, 400, "bad from date (expected YYYY-MM-DD)")
			return
		}
		q.Min = t.Unix()
	}
	if to := strings.TrimSpace(r.URL.Query().Get("to")); to != "" {
		t, err := time.ParseInLocation("2006-01-02", to, loc)
		if err != nil {
			apiError(w, 400, "bad to date (expected YYYY-MM-DD)")
			return
		}
		q.Max = t.AddDate(0, 0, 1).Unix()
	}

	name := "musicdiary-listens"
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		cw := csv.NewWriter(w)
		cw.Write([]string{"listened_at", "timestamp", "artist", "track", "album", "recording_mbid", "release_mbid", "artist_mbid", "loved", "client"})
		strPtr := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		_ = s.st.ExportListens(r.Context(), q, func(l store.Listen) error {
			loved := "0"
			if l.Loved {
				loved = "1"
			}
			return cw.Write([]string{
				strconv.FormatInt(l.ListenedAt, 10),
				time.Unix(l.ListenedAt, 0).In(loc).Format(time.RFC3339),
				l.Artist,
				l.Track,
				l.Album,
				strPtr(l.TrackMBID),
				strPtr(l.AlbumMBID),
				strPtr(l.ArtistMBID),
				loved,
				l.Client,
			})
		})
		cw.Flush()
		return
	}

	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.jsonl"`)
	bw := bufio.NewWriter(w)
	enc := json.NewEncoder(bw)
	enc.SetEscapeHTML(false)
	_ = s.st.ExportListens(r.Context(), q, func(l store.Listen) error {
		meta := map[string]any{
			"artist_name": l.Artist,
			"track_name":  l.Track,
		}
		if l.Album != "" {
			meta["release_name"] = l.Album
		}
		add := map[string]any{}
		if l.TrackMBID != nil && *l.TrackMBID != "" {
			add["recording_mbid"] = *l.TrackMBID
		}
		if l.AlbumMBID != nil && *l.AlbumMBID != "" {
			add["release_mbid"] = *l.AlbumMBID
		}
		if l.ArtistMBID != nil && *l.ArtistMBID != "" {
			add["artist_mbids"] = []string{*l.ArtistMBID}
		}
		if l.DurationMs != nil && *l.DurationMs > 0 {
			add["duration_ms"] = *l.DurationMs
		}
		if l.Client != "" {
			add["submission_client"] = l.Client
		}
		if len(add) > 0 {
			meta["additional_info"] = add
		}
		return enc.Encode(map[string]any{
			"listened_at":    l.ListenedAt,
			"track_metadata": meta,
		})
	})
	bw.Flush()
}

// ---- artists, albums, tracks ----------------------------------------------

func (s *Server) entityExtras(ctx context.Context, col string, id int64, rg *store.Range) map[string]any {
	out := map[string]any{}
	if rg != nil {
		out["range"] = rg
		if es, err := s.st.EntityPeriodStats(ctx, col, id, *rg); err == nil {
			out["stats"] = es
		}
		if tl, err := s.st.Timeline(ctx, *rg, "", col, id); err == nil {
			out["timeline"] = tl
		}
	} else {
		out["range"] = store.Range{Period: "all", Label: "All time"}
		if es, err := s.st.EntityStats(ctx, col, id); err == nil {
			out["stats"] = es
		}
		if erg, err := s.st.EntityRange(col, id); err == nil {
			if tl, err := s.st.Timeline(ctx, erg, "", col, id); err == nil {
				out["timeline"] = tl
			}
		}
	}
	q := store.ListenQuery{Limit: 20}
	if rg != nil {
		q.Min, q.Max = rg.From, rg.To
	}
	switch col {
	case "artist_id":
		q.ArtistID = id
	case "album_id":
		q.AlbumID = id
	case "track_id":
		q.TrackID = id
	}
	if ls, err := s.st.Listens(ctx, q); err == nil {
		out["recent"] = ls
	}
	return out
}

func (s *Server) handleArtist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		a, err := s.st.Artist(r.Context(), id)
		if err != nil {
			return nil, err
		}
		if _, enriched, _ := s.st.ArtistTarget(id); !enriched {
			s.enr.Request("artist", id)
		}
		out := s.entityExtras(r.Context(), "artist_id", id, rg)
		out["artist"] = a
		if rg != nil {
			out["albums"], _ = s.st.ArtistAlbumsInRange(r.Context(), id, *rg)
			tracks, tracksTotal, _ := s.st.ArtistTracksInRange(r.Context(), id, *rg, 50, 0)
			out["tracks"] = tracks
			out["tracks_total"] = tracksTotal
		} else {
			out["albums"], _ = s.st.ArtistAlbums(r.Context(), id)
			tracks, tracksTotal, _ := s.st.ArtistTracks(r.Context(), id, 50, 0)
			out["tracks"] = tracks
			out["tracks_total"] = tracksTotal
		}
		out["collaborators"], _ = s.st.ArtistCollaborators(r.Context(), id, rg, 12)
		_, err = os.Stat(s.enr.ImagePath("artist", id, "bg"))
		out["has_background"] = err == nil
		return out, nil
	})
}

func (s *Server) handleArtistTracks(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		if _, err := s.st.Artist(r.Context(), id); err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 50))
		if limit < 1 || limit > 500 {
			limit = 50
		}
		offset := int(qInt(r, "offset", 0))
		if offset < 0 {
			offset = 0
		}
		var ts []store.Track
		var total int64
		if rg != nil {
			ts, total, err = s.st.ArtistTracksInRange(r.Context(), id, *rg, limit, offset)
		} else {
			ts, total, err = s.st.ArtistTracks(r.Context(), id, limit, offset)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"tracks": ts, "total": total}, nil
	})
}

func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		a, err := s.st.Album(r.Context(), id)
		if err != nil {
			return nil, err
		}
		if _, enriched, _ := s.st.AlbumTarget(id); !enriched {
			s.enr.Request("album", id)
		}
		out := s.entityExtras(r.Context(), "album_id", id, rg)
		out["album"] = a
		if rg != nil {
			out["tracks"], _ = s.st.AlbumTracksInRange(r.Context(), id, *rg)
		} else {
			out["tracks"], _ = s.st.AlbumTracks(r.Context(), id)
		}
		return out, nil
	})
}

func (s *Server) handleTrack(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		t, err := s.st.Track(r.Context(), id)
		if err != nil {
			return nil, err
		}
		out := s.entityExtras(r.Context(), "track_id", id, rg)
		out["track"] = t
		return out, nil
	})
}

func (s *Server) handleRefresh(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			apiError(w, 400, "bad id")
			return
		}
		if err := s.st.ResetEnrichment(kind, id); err != nil {
			serverError(w, err)
			return
		}
		s.enr.Request(kind, id)
		writeJSON(w, 202, map[string]any{"ok": true})
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, 200, store.SearchResult{Artists: []store.Artist{}, Albums: []store.Album{}, Tracks: []store.Track{}})
		return
	}
	limit := int(qInt(r, "limit", 8))
	if limit < 1 || limit > 100 {
		limit = 8
	}
	res, err := s.st.Search(r.Context(), q, limit)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

// ---- loved -----------------------------------------------------------------

func (s *Server) handleLoved(w http.ResponseWriter, r *http.Request) {
	limit := int(qInt(r, "limit", 50))
	if limit < 1 || limit > 500 {
		limit = 50
	}
	offset := int(qInt(r, "offset", 0))
	if offset < 0 {
		offset = 0
	}
	ts, total, err := s.st.Loved(r.Context(), limit, offset)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"tracks": ts, "total": total})
}

func (s *Server) handleLove(loved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			apiError(w, 400, "bad id")
			return
		}
		if err := s.st.SetLoved(r.Context(), id, loved, 0); err != nil {
			serverError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"loved": loved})
	}
}

// ---- imports ---------------------------------------------------------------

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.st.Jobs(20)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": jobs})
}

type importReq struct {
	User        string `json:"user"`
	Token       string `json:"token"`
	BaseURL     string `json:"base_url"`
	Listens     *bool  `json:"listens"`
	Loved       *bool  `json:"loved"`
	Incremental bool   `json:"incremental"` // only import listens newer than the newest one from this source
	Since       int64  `json:"since"`
}

func (q importReq) flags() (bool, bool) {
	l, v := true, true
	if q.Listens != nil {
		l = *q.Listens
	}
	if q.Loved != nil {
		v = *q.Loved
	}
	return l, v
}

func (s *Server) handleImportLastFM(w http.ResponseWriter, r *http.Request) {
	var q importReq
	if err := decodeBody(r, &q); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	l, v := q.flags()
	since := q.Since
	if q.Incremental {
		since = s.st.LatestListen(r.Context(), "lastfm")
	}
	id, err := s.imp.StartLastFM(importer.LastFMParams{User: q.User, Since: since, Listens: l, Loved: v})
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"job": id})
}

func (s *Server) handleImportLB(w http.ResponseWriter, r *http.Request) {
	var q importReq
	if err := decodeBody(r, &q); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	l, v := q.flags()
	since := q.Since
	if q.Incremental {
		since = s.st.LatestListen(r.Context(), "listenbrainz")
	}
	id, err := s.imp.StartListenBrainz(importer.ListenBrainzParams{User: q.User, Token: q.Token, BaseURL: q.BaseURL, Since: since, Listens: l, Loved: v})
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"job": id})
}

func (s *Server) handleImportFile(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4<<30)
	mr, err := r.MultipartReader()
	if err != nil {
		apiError(w, 400, "multipart upload with a 'file' field expected")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			apiError(w, 400, "no file uploaded")
			return
		}
		if part.FormName() != "file" {
			continue
		}
		os.MkdirAll(s.tmpDir, 0o750)
		f, err := os.CreateTemp(s.tmpDir, "upload-*")
		if err != nil {
			serverError(w, err)
			return
		}
		_, err = io.Copy(f, part)
		f.Close()
		if err != nil {
			os.Remove(f.Name())
			apiError(w, 400, "upload failed: "+err.Error())
			return
		}
		id, err := s.imp.StartFile(f.Name(), filepath.Base(part.FileName()))
		if err != nil {
			os.Remove(f.Name())
			serverError(w, err)
			return
		}
		writeJSON(w, 202, map[string]any{"job": id})
		return
	}
}

func (s *Server) handleCancelImport(w http.ResponseWriter, r *http.Request) {
	id, _ := pathID(r)
	writeJSON(w, 200, map[string]any{"cancelled": s.imp.Cancel(id)})
}

// ---- settings --------------------------------------------------------------

var settingKeys = []string{"lastfm_key", "fanart_key", "timezone", "public", "wiki_lang", "enrich_disabled", "username", relay.KeyEnabled, relay.KeyURL, relay.KeyToken}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	out := map[string]any{}
	for _, k := range settingKeys {
		out[k] = s.st.Setting(k)
	}
	out["password_set"] = s.passwordSet()
	writeJSON(w, 200, out)
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	var body map[string]*string
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	// Validate password change before mutating any settings.
	if pw, ok := body["password"]; ok && pw != nil {
		if len(*pw) > maxPasswordLen {
			apiError(w, 400, "password is too long")
			return
		}
		if *pw != "" && len(*pw) < 6 {
			apiError(w, 400, "password must have at least 6 characters")
			return
		}
		if s.passwordSet() {
			cur := body["current_password"]
			if cur == nil || !checkPassword(s.st.Setting("password_hash"), *cur) {
				apiError(w, 403, "current password is incorrect")
				return
			}
		}
	}
	for _, k := range settingKeys {
		v, ok := body[k]
		if !ok || v == nil {
			continue
		}
		val := strings.TrimSpace(*v)
		switch k {
		case "timezone":
			if val != "" {
				loc, err := time.LoadLocation(val)
				if err != nil {
					apiError(w, 400, "unknown time zone "+val)
					return
				}
				s.st.SetLocation(loc)
			}
		case relay.KeyURL:
			if val != "" && !validateHTTPURL(val) {
				apiError(w, 400, "relay URL must be a valid http:// or https:// URL")
				return
			}
		case "wiki_lang":
			val = strings.ToLower(val)
			if val != "" && !wikiLangRe.MatchString(val) {
				apiError(w, 400, "invalid Wikipedia language code")
				return
			}
		case "public", "enrich_disabled", relay.KeyEnabled:
			if val != "1" {
				val = "0"
			}
		case "username":
			if val == "" || strings.ContainsAny(val, "/ ?#") {
				apiError(w, 400, "invalid username")
				return
			}
		}
		if err := s.st.SetSetting(k, val); err != nil {
			serverError(w, err)
			return
		}
	}
	if pw, ok := body["password"]; ok && pw != nil {
		hash := ""
		if *pw != "" {
			hash = HashPassword(*pw)
		}
		if err := s.st.SetSetting("password_hash", hash); err != nil {
			serverError(w, err)
			return
		}
		// Invalidate all existing sessions on password change/removal.
		_ = s.st.ClearSessions()
		if hash != "" {
			if err := s.setSession(w, r); err != nil {
				serverError(w, err)
				return
			}
		}
	}
	s.enr.Wake()
	s.rel.Wake()
	s.handleSettings(w, r)
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ts, err := s.st.Tokens()
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"tokens": ts})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	decodeBody(r, &body)
	if body.Name == "" {
		body.Name = "client"
	}
	tok, err := s.st.CreateToken(body.Name)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"token": tok, "name": body.Name})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	if err := s.st.DeleteToken(r.PathValue("token")); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleEnrichStatus(w http.ResponseWriter, r *http.Request) {
	worker := s.enr.Status()
	if !s.authed(r) {
		delete(worker, "error")
	}
	writeJSON(w, 200, map[string]any{"counts": s.st.EnrichStatus(), "worker": worker})
}

func (s *Server) handleEnrichRetry(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ResetEnrichment("missing", 0); err != nil {
		serverError(w, err)
		return
	}
	s.enr.Wake()
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (s *Server) handleRelayStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, s.rel.Status(r.Context()))
}

// handleRelayTest checks a token, taken from the body or the saved settings.
func (s *Server) handleRelayTest(w http.ResponseWriter, r *http.Request) {
	var body struct {
		URL   *string `json:"url"`
		Token *string `json:"token"`
	}
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	savedURL := s.st.Setting(relay.KeyURL)
	u, tok := savedURL, s.st.Setting(relay.KeyToken)
	if body.URL != nil {
		u = strings.TrimSpace(*body.URL)
		if u != "" && !validateHTTPURL(u) {
			apiError(w, 400, "relay URL must be a valid http:// or https:// URL")
			return
		}
		// Never forward the saved relay token to a different server URL.
		if body.Token == nil && normalizeRelayURL(u) != normalizeRelayURL(savedURL) {
			apiError(w, 400, "token is required when testing a different server URL")
			return
		}
	}
	if body.Token != nil {
		tok = strings.TrimSpace(*body.Token)
	}
	if tok == "" {
		apiError(w, 400, "no token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	user, err := s.rel.Validate(ctx, u, tok)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"user_name": user})
}

func (s *Server) handleRelayRetry(w http.ResponseWriter, r *http.Request) {
	if err := s.rel.Retry(r.Context()); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (s *Server) handleRelayClear(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ClearRelay(r.Context()); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
