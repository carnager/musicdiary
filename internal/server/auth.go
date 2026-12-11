package server

import (
	"context"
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
	sessionCookie  = "md_session"
	maxPasswordLen = 1024
)

type ctxKey int

const (
	ctxActor ctxKey = iota
	ctxTarget
)

func actorFrom(r *http.Request) *store.User {
	u, _ := r.Context().Value(ctxActor).(*store.User)
	return u
}

func targetFrom(r *http.Request) *store.User {
	u, _ := r.Context().Value(ctxTarget).(*store.User)
	return u
}

func withUsers(r *http.Request, actor, target *store.User) *http.Request {
	ctx := context.WithValue(r.Context(), ctxActor, actor)
	ctx = context.WithValue(ctx, ctxTarget, target)
	return r.WithContext(ctx)
}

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

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, userID int64) error {
	tok := store.RandomHex(32)
	exp := time.Now().Add(90 * 24 * time.Hour).Unix()
	if err := s.st.CreateSession(userID, hashSessionToken(tok), exp); err != nil {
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

func (s *Server) sessionUser(r *http.Request) *store.User {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 64 {
		return nil
	}
	uid, ok := s.st.ValidSession(hashSessionToken(c.Value))
	if !ok {
		return nil
	}
	u, err := s.st.UserByID(uid)
	if err != nil {
		return nil
	}
	return u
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

func (s *Server) tokenUser(r *http.Request) *store.User {
	uid, ok := s.st.ValidToken(requestToken(r))
	if !ok {
		return nil
	}
	u, err := s.st.UserByID(uid)
	if err != nil {
		return nil
	}
	return u
}

// passwordlessUser returns the sole account when the server is in single-user
// passwordless mode; otherwise nil.
func (s *Server) passwordlessUser() *store.User {
	if s.st.UserCount() != 1 {
		return nil
	}
	u, err := s.st.DefaultUser()
	if err != nil || u.PasswordHash != "" {
		return nil
	}
	return u
}

// resolveActor identifies the authenticated user (session, API token, or
// single-user passwordless mode).
func (s *Server) resolveActor(r *http.Request) (u *store.User, byToken bool) {
	if u := s.sessionUser(r); u != nil {
		return u, false
	}
	if u := s.tokenUser(r); u != nil {
		return u, true
	}
	if u := s.passwordlessUser(); u != nil {
		return u, false
	}
	return nil, false
}

// resolveReadTarget determines which user's diary a read request targets.
// When ?user= is present, it must exist and be either public or the actor's
// own account; otherwise 404 is returned so private usernames are not leaked.
func (s *Server) resolveReadTarget(r *http.Request, actor *store.User) (*store.User, int, string) {
	reqUser := strings.TrimSpace(r.URL.Query().Get("user"))
	if reqUser != "" {
		u, err := s.st.UserByUsername(reqUser)
		if err == nil && (u.Public || (actor != nil && actor.ID == u.ID)) {
			return u, 0, ""
		}
		return nil, 404, "user not found"
	}
	if actor != nil {
		return actor, 0, ""
	}
	if s.st.UserCount() == 1 {
		if u, err := s.st.DefaultUser(); err == nil && u.Public {
			return u, 0, ""
		}
	}
	return nil, 401, "login required"
}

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

// read wraps handlers that expose a user's diary data (own or public ?user=).
func (s *Server) read(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, _ := s.resolveActor(r)
		target, code, msg := s.resolveReadTarget(r, actor)
		if target == nil {
			apiError(w, code, msg)
			return
		}
		h(w, withUsers(r, actor, target))
	}
}

// write wraps handlers that change the actor's listening data (session or API token).
func (s *Server) write(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		actor, byToken := s.resolveActor(r)
		if actor == nil {
			apiError(w, 401, "login required")
			return
		}
		// Non-token requests (cookie sessions and passwordless mode) must come
		// from our own origin.
		if !byToken && !checkSameOrigin(r) {
			apiError(w, 403, "cross origin request rejected")
			return
		}
		h(w, withUsers(r, actor, actor))
	}
}

// account wraps account management handlers (settings, tokens, relay, imports).
// Requires a web session (or single-user passwordless mode); scrobbler API
// tokens are never accepted.
func (s *Server) account(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := s.sessionUser(r)
		if u == nil {
			u = s.passwordlessUser()
		}
		if u == nil {
			if s.tokenUser(r) != nil {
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
		h(w, withUsers(r, u, u))
	}
}

// sysAdmin wraps server-administration handlers (user management, enricher retry).
func (s *Server) sysAdmin(h http.HandlerFunc) http.HandlerFunc {
	return s.account(func(w http.ResponseWriter, r *http.Request) {
		u := actorFrom(r)
		if u == nil || !u.IsAdmin {
			apiError(w, 403, "admin access required")
			return
		}
		h(w, r)
	})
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
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
		apiError(w, 400, "bad request")
		return
	}
	uname := strings.TrimSpace(body.Username)
	var u *store.User
	var err error
	if uname == "" && s.st.UserCount() == 1 {
		u, err = s.st.DefaultUser()
	} else if uname != "" {
		u, err = s.st.UserByUsername(uname)
	}
	if err != nil || u == nil || u.PasswordHash == "" || !checkPassword(u.PasswordHash, body.Password) {
		s.loginLim.fail(ip)
		time.Sleep(250 * time.Millisecond)
		apiError(w, 401, "wrong username or password")
		return
	}
	s.loginLim.reset(ip)
	if err := s.setSession(w, r, u.ID); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "username": u.Username, "is_admin": u.IsAdmin})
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
