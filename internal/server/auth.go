package server

import (
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/store"
)

const (
	sessionCookie = "md_session"
	maxPasswordLen = 1024
)

// HashPassword returns a "pbkdf2$iter$salt$hash" string.
func HashPassword(pw string) string {
	salt := store.RandomHex(16)
	h, _ := pbkdf2.Key(sha256.New, pw, []byte(salt), 210000, 32)
	return fmt.Sprintf("pbkdf2$210000$%s$%s", salt, hex.EncodeToString(h))
}

func checkPassword(stored, pw string) bool {
	if len(pw) > maxPasswordLen {
		return false
	}
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2" {
		return false
	}
	iter, err := strconv.Atoi(p[1])
	if err != nil || iter <= 0 {
		return false
	}
	want, err := hex.DecodeString(p[3])
	if err != nil || len(want) != 32 {
		return false
	}
	h, err := pbkdf2.Key(sha256.New, pw, []byte(p[2]), iter, 32)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(h, want) == 1
}

func hashSessionToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request) error {
	tok := store.RandomHex(32)
	exp := time.Now().Add(90 * 24 * time.Hour).Unix()
	if err := s.st.CreateSession(hashSessionToken(tok), exp); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    tok,
		Path:     "/",
		Expires:  time.Unix(exp, 0),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	return nil
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 64 {
		return false
	}
	return s.st.ValidSession(hashSessionToken(c.Value))
}

// requestToken extracts a ListenBrainz style token ("Authorization: Token x",
// "Bearer x" or ?token=x).
func requestToken(r *http.Request) string {
	h := r.Header.Get("Authorization")
	for _, p := range []string{"Token ", "token ", "Bearer ", "bearer "} {
		if strings.HasPrefix(h, p) {
			return strings.TrimSpace(h[len(p):])
		}
	}
	return r.URL.Query().Get("token")
}

func (s *Server) passwordSet() bool { return s.st.Setting("password_hash") != "" }
func (s *Server) isPublic() bool    { return s.st.Setting("public") == "1" }

// authed reports whether the request may modify data (via session or API token).
func (s *Server) authed(r *http.Request) bool {
	if !s.passwordSet() {
		return true
	}
	return s.validSession(r) || s.st.ValidToken(requestToken(r))
}

func (s *Server) canRead(r *http.Request) bool { return s.isPublic() || s.authed(r) }

// checkSameOrigin rejects cross-origin browser requests based on Sec-Fetch-Site
// and Origin headers.
func checkSameOrigin(r *http.Request) bool {
	if sfs := r.Header.Get("Sec-Fetch-Site"); sfs != "" && sfs != "same-origin" && sfs != "none" {
		return false
	}
	if o := r.Header.Get("Origin"); o != "" {
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
			return false
		}
		if u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
			return false
		}
	}
	return true
}

// read wraps handlers that only expose data.
func (s *Server) read(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.canRead(r) {
			apiError(w, 401, "login required")
			return
		}
		h(w, r)
	}
}

// write wraps handlers that change listening data (accepts session or API token).
func (s *Server) write(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		byToken := s.st.ValidToken(requestToken(r))
		if s.passwordSet() && !s.validSession(r) && !byToken {
			apiError(w, 401, "login required")
			return
		}
		// Non-token requests (cookie sessions and passwordless mode) must come
		// from our own origin.
		if !byToken && !checkSameOrigin(r) {
			apiError(w, 403, "cross origin request rejected")
			return
		}
		h(w, r)
	}
}

// admin wraps administrative handlers (settings, tokens, relay, imports).
// When a password is set, a web session is required; scrobbler API tokens are
// not accepted.
func (s *Server) admin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.passwordSet() && !s.validSession(r) {
			if s.st.ValidToken(requestToken(r)) {
				apiError(w, 403, "web session required")
				return
			}
			apiError(w, 401, "login required")
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !checkSameOrigin(r) {
			apiError(w, 403, "cross origin request rejected")
			return
		}
		h(w, r)
	}
}

// loginLimiter throttles failed login attempts per remote IP and globally so
// brute-force and PBKDF2 CPU exhaustion are blocked before hashing.
type loginLimiter struct {
	mu     sync.Mutex
	perIP  map[string][]time.Time
	global []time.Time
}

const (
	loginIPWindow     = 5 * time.Minute
	loginIPMax        = 10
	loginGlobalWindow = time.Minute
	loginGlobalMax    = 60
)

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func pruneTimes(ts []time.Time, cutoff time.Time) []time.Time {
	n := 0
	for _, t := range ts {
		if t.After(cutoff) {
			ts[n] = t
			n++
		}
	}
	return ts[:n]
}

func (l *loginLimiter) allow(ip string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.global = pruneTimes(l.global, now.Add(-loginGlobalWindow))
	if len(l.global) >= loginGlobalMax {
		return false
	}
	if l.perIP != nil {
		ts := pruneTimes(l.perIP[ip], now.Add(-loginIPWindow))
		if len(ts) == 0 {
			delete(l.perIP, ip)
		} else {
			l.perIP[ip] = ts
		}
		if len(ts) >= loginIPMax {
			return false
		}
	}
	l.global = append(l.global, now)
	return true
}

func (l *loginLimiter) fail(ip string) {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.perIP == nil {
		l.perIP = map[string][]time.Time{}
	}
	if len(l.perIP) > 4096 {
		cutoff := now.Add(-loginIPWindow)
		for k, ts := range l.perIP {
			if pruned := pruneTimes(ts, cutoff); len(pruned) == 0 {
				delete(l.perIP, k)
			} else {
				l.perIP[k] = pruned
			}
		}
		if len(l.perIP) > 4096 {
			l.perIP = map[string][]time.Time{}
		}
	}
	l.perIP[ip] = append(l.perIP[ip], now)
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	delete(l.perIP, ip)
	l.mu.Unlock()
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !checkSameOrigin(r) {
		apiError(w, 403, "cross origin request rejected")
		return
	}
	ip := remoteIP(r)
	if !s.loginLim.allow(ip) {
		apiError(w, 429, "too many login attempts, try again later")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		apiError(w, 400, "bad request")
		return
	}
	hash := s.st.Setting("password_hash")
	if hash == "" || !checkPassword(hash, body.Password) {
		s.loginLim.fail(ip)
		time.Sleep(250 * time.Millisecond)
		apiError(w, 401, "wrong password")
		return
	}
	s.loginLim.reset(ip)
	if err := s.setSession(w, r); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !checkSameOrigin(r) {
		apiError(w, 403, "cross origin request rejected")
		return
	}
	if c, err := r.Cookie(sessionCookie); err == nil && len(c.Value) == 64 {
		s.st.DeleteSession(hashSessionToken(c.Value))
	}
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	writeJSON(w, 200, map[string]any{"ok": true})
}
