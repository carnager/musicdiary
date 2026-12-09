package server

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/store"
)

const sessionCookie = "md_session"

// HashPassword returns a "pbkdf2$iter$salt$hash" string.
func HashPassword(pw string) string {
	salt := store.RandomHex(16)
	h, _ := pbkdf2.Key(sha256.New, pw, []byte(salt), 210000, 32)
	return fmt.Sprintf("pbkdf2$210000$%s$%s", salt, hex.EncodeToString(h))
}

func checkPassword(stored, pw string) bool {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2" {
		return false
	}
	iter, _ := strconv.Atoi(p[1])
	h, err := pbkdf2.Key(sha256.New, pw, []byte(p[2]), iter, 32)
	if err != nil {
		return false
	}
	want, _ := hex.DecodeString(p[3])
	return subtle.ConstantTimeCompare(h, want) == 1
}

func (s *Server) secret() []byte {
	sec := s.st.Setting("session_secret")
	if sec == "" {
		sec = store.RandomHex(32)
		s.st.SetSetting("session_secret", sec)
	}
	return []byte(sec)
}

func (s *Server) sign(payload string) string {
	m := hmac.New(sha256.New, s.secret())
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request) {
	exp := time.Now().Add(90 * 24 * time.Hour).Unix()
	payload := strconv.FormatInt(exp, 10)
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: payload + "." + s.sign(payload), Path: "/",
		Expires: time.Unix(exp, 0), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: r.TLS != nil,
	})
}

func (s *Server) validSession(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	payload, sig, ok := strings.Cut(c.Value, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.sign(payload))) {
		return false
	}
	exp, _ := strconv.ParseInt(payload, 10, 64)
	return exp > time.Now().Unix()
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

// authed reports whether the request may modify data.
func (s *Server) authed(r *http.Request) bool {
	if !s.passwordSet() {
		return true
	}
	return s.validSession(r) || s.st.ValidToken(requestToken(r))
}

func (s *Server) canRead(r *http.Request) bool { return s.isPublic() || s.authed(r) }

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

// write wraps handlers that change data.
func (s *Server) write(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.authed(r) {
			apiError(w, 401, "login required")
			return
		}
		// Cookie-authenticated writes must come from our own origin.
		if o := r.Header.Get("Origin"); o != "" && requestToken(r) == "" {
			if !strings.HasSuffix(o, "://"+r.Host) {
				apiError(w, 403, "cross origin request rejected")
				return
			}
		}
		h(w, r)
	}
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Password string `json:"password"`
	}
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "bad request")
		return
	}
	hash := s.st.Setting("password_hash")
	if hash == "" || !checkPassword(hash, body.Password) {
		time.Sleep(500 * time.Millisecond)
		apiError(w, 401, "wrong password")
		return
	}
	s.setSession(w, r)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1})
	writeJSON(w, 200, map[string]any{"ok": true})
}
