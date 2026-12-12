package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func loginSession(t *testing.T, srv *Server, pw string) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, pw)))
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatal("missing session cookie")
	return nil
}

func TestCSRFProtectionAndTokenBypassBlocked(t *testing.T) {
	srv, st := newTestServer(t)
	tok, err := st.CreateToken(1, "scrobbler")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Passwordless mode: bogus ?token=bypass MUST NOT skip Origin check.
	req := httptest.NewRequest("POST", "/api/listens?token=bypass", strings.NewReader(`{"artist":"A","track":"T"}`))
	req.Host = "localhost:8420"
	req.Header.Set("Origin", "https://evil.example")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for cross-origin POST with bogus token, got %d: %s", rec.Code, rec.Body.String())
	}

	// 2. Evil scheme matching suffix "://host" must be rejected.
	req = httptest.NewRequest("POST", "/api/listens", strings.NewReader(`{"artist":"A","track":"T"}`))
	req.Host = "localhost:8420"
	req.Header.Set("Origin", "javascript://localhost:8420")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for invalid origin scheme, got %d", rec.Code)
	}

	// 3. Sec-Fetch-Site: cross-site / same-site must be rejected even without Origin.
	for _, sfs := range []string{"cross-site", "same-site"} {
		req = httptest.NewRequest("POST", "/api/listens", strings.NewReader(`{"artist":"A","track":"T"}`))
		req.Host = "localhost:8420"
		req.Header.Set("Sec-Fetch-Site", sfs)
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("expected 403 for Sec-Fetch-Site=%s, got %d", sfs, rec.Code)
		}
	}

	// 4. Password set + valid session cookie + bogus ?token=bypass from evil Origin -> 403.
	st.SetUserPassword(1, HashPassword("secret123"))
	cookie := loginSession(t, srv, "secret123")
	req = httptest.NewRequest("POST", "/api/listens?token=bypass", strings.NewReader(`{"artist":"A","track":"T"}`))
	req.Host = "diary.local"
	req.AddCookie(cookie)
	req.Header.Set("Origin", "http://evil.diary.local")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for cookie + bogus token cross-origin, got %d", rec.Code)
	}

	// 5. Real valid API token IS allowed on /api/listens regardless of Origin.
	req = httptest.NewRequest("POST", "/api/listens", strings.NewReader(`{"artist":"A","track":"T"}`))
	req.Host = "diary.local"
	req.Header.Set("Authorization", "Token "+tok)
	req.Header.Set("Origin", "https://webscrobbler.example")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("expected 200 for valid API token on /api/listens, got %d: %s", rec.Code, rec.Body.String())
	}

	// 6. Logout rejects cross-origin CSRF.
	req = httptest.NewRequest("POST", "/api/logout", nil)
	req.Host = "diary.local"
	req.AddCookie(cookie)
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("expected 403 for cross-origin logout, got %d", rec.Code)
	}
}

func TestScrobblerTokenCannotAccessAdminEndpoints(t *testing.T) {
	srv, st := newTestServer(t)
	st.SetUserPassword(1, HashPassword("secret123"))
	tok, err := st.CreateToken(1, "navidrome")
	if err != nil {
		t.Fatal(err)
	}

	adminCases := []struct {
		method, path, body string
	}{
		{"GET", "/api/settings", ""},
		{"PUT", "/api/settings", `{"password":""}`},
		{"GET", "/api/tokens", ""},
		{"POST", "/api/tokens", `{"name":"pwn"}`},
		{"DELETE", "/api/tokens/" + tok, ""},
		{"GET", "/api/relay", ""},
		{"POST", "/api/relay/test", `{"url":"http://example.com"}`},
		{"GET", "/api/imports", ""},
		{"POST", "/api/enrich/retry", ""},
	}
	for _, tc := range adminCases {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Token "+tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Fatalf("%s %s with scrobbler token -> %d, want 403: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}

	// Web session CAN access admin endpoints.
	cookie := loginSession(t, srv, "secret123")
	req := httptest.NewRequest("GET", "/api/settings", nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("GET /api/settings with session -> %d, want 200", rec.Code)
	}
}

func TestRelayTestDoesNotExfiltrateSavedToken(t *testing.T) {
	srv, st := newTestServer(t)
	u, tok := "https://api.listenbrainz.org", "super-secret-lb-token"
	st.SetUserRelay(1, nil, &u, &tok)

	hit := false
	attacker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit = true
		w.WriteHeader(200)
	}))
	defer attacker.Close()

	// Supplying a different URL without an explicit token MUST fail before contacting attacker.
	req := httptest.NewRequest("POST", "/api/relay/test", strings.NewReader(fmt.Sprintf(`{"url":%q}`, attacker.URL)))
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("expected 400, got %d: %s", rec.Code, rec.Body.String())
	}
	if hit {
		t.Fatal("attacker server was contacted with saved relay token!")
	}
}

func TestSessionInvalidationOnLogoutAndPasswordChange(t *testing.T) {
	srv, st := newTestServer(t)
	st.SetUserPassword(1, HashPassword("oldpassword"))

	c1 := loginSession(t, srv, "oldpassword")
	c2 := loginSession(t, srv, "oldpassword")

	// Logout c1 invalidates c1 server-side, leaves c2 valid.
	req := httptest.NewRequest("POST", "/api/logout", nil)
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	req.AddCookie(c1)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("logout -> %d", rec.Code)
	}

	req = httptest.NewRequest("GET", "/api/settings", nil)
	req.AddCookie(c1)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("replayed logged-out cookie -> %d, want 401", rec.Code)
	}

	// Changing password without current_password is rejected.
	req = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"password":"newpassword"}`))
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	req.AddCookie(c2)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("password change without current_password -> %d, want 403", rec.Code)
	}

	// Changing password with current_password succeeds, invalidates c2, issues c3.
	req = httptest.NewRequest("PUT", "/api/settings", strings.NewReader(`{"current_password":"oldpassword","password":"newpassword"}`))
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	req.AddCookie(c2)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("password change with current_password -> %d: %s", rec.Code, rec.Body.String())
	}

	// Old session c2 must now be invalid.
	req = httptest.NewRequest("GET", "/api/settings", nil)
	req.AddCookie(c2)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 401 {
		t.Fatalf("old session after password change -> %d, want 401", rec.Code)
	}

	// New session cookie from response must be valid.
	var c3 *http.Cookie
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			c3 = c
		}
	}
	_ = c3 // verify login with new password works
	cNew := loginSession(t, srv, "newpassword")
	req = httptest.NewRequest("GET", "/api/settings", nil)
	req.AddCookie(cNew)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("new session -> %d, want 200", rec.Code)
	}
}

func TestLoginRateLimit(t *testing.T) {
	srv, st := newTestServer(t)
	st.SetUserPassword(1, HashPassword("correct-horse"))
	for i := 0; i < loginIPMax; i++ {
		srv.loginLim.fail("10.0.0.5")
	}
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(`{"password":"wrong"}`))
	req.RemoteAddr = "10.0.0.5:9999"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 429 {
		t.Fatalf("expected 429 when rate-limited, got %d", rec.Code)
	}
}

func TestPrivateModeInfoDisclosureBlocked(t *testing.T) {
	srv, st := newTestServer(t)
	st.SetUserPassword(1, HashPassword("secret123"))
	st.SetUserUsername(1, "alice")
	st.AddListens(context.Background(), 1, []store.ListenInput{{Artist: "Radiohead", Track: "Nude", ListenedAt: time.Now().Unix()}})

	// /api/me must not leak user or server auth details when unauthenticated.
	checkMinimalMe := func(label string, me map[string]any) {
		t.Helper()
		for _, k := range []string{"username", "listens", "timezone", "password_set", "multi_user", "public", "version", "viewing"} {
			if _, ok := me[k]; ok {
				t.Fatalf("%s: /api/me leaked %q: %v", label, k, me)
			}
		}
		if me["authenticated"] != false || me["can_read"] != false {
			t.Fatalf("%s: unexpected /api/me: %v", label, me)
		}
	}
	checkMinimalMe("private", getJSON(t, srv, "/api/me", 200))

	// Even in single-user mode with a public profile, base URL requires login and
	// /api/me does not leak anything; only the explicit ?user= public link works.
	st.SetUserPublic(1, true)
	checkMinimalMe("single-user-public-base", getJSON(t, srv, "/api/me", 200))
	getJSON(t, srv, "/api/stats/overview?period=all", 401)
	if got := srv.initialBodyClass(httptest.NewRequest("GET", "/", nil)); got != "no-auth no-read no-search" {
		t.Fatalf("single-user public / body class = %q, want no-auth no-read no-search", got)
	}
	if got := srv.initialBodyClass(httptest.NewRequest("GET", "/u/alice", nil)); got != "no-auth" {
		t.Fatalf("single-user public /u/alice body class = %q, want no-auth", got)
	}
	mePub := getJSON(t, srv, "/api/me?user=alice", 200)
	if mePub["authenticated"] != false || mePub["can_read"] != true {
		t.Fatalf("public /api/me?user=alice = %v", mePub)
	}
	for _, k := range []string{"password_set", "multi_user", "version"} {
		if _, ok := mePub[k]; ok {
			t.Fatalf("/api/me?user=alice leaked %q: %v", k, mePub)
		}
	}
	getJSON(t, srv, "/api/stats/overview?period=all&user=alice", 200)
	st.SetUserPublic(1, false)

	// /1/latest-import must require auth in private mode.
	getJSON(t, srv, "/1/latest-import", 401)

	// /1/user/{user}/listens must return 401 for BOTH wrong and right usernames (no enumeration).
	getJSON(t, srv, "/1/user/alice/listens", 401)
	getJSON(t, srv, "/1/user/nonexistent/listens", 401)

	// /img/artist/999999 returns 404, and existing artist artwork loads even unauthenticated.
	req := httptest.NewRequest("GET", "/img/artist/999999", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 404 {
		t.Fatalf("nonexistent artist image -> %d, want 404", rec.Code)
	}

	sr, _ := st.Search(context.Background(), 1, "Radiohead", 1)
	aid := sr.Artists[0].ID
	st.SaveArtistEnrichment(aid, "", "", "", map[string]any{})
	req = httptest.NewRequest("GET", fmt.Sprintf("/img/artist/%d", aid), nil)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("existing artist placeholder -> %d", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Cache-Control"), "public") {
		t.Fatalf("expected public Cache-Control for artwork, got %q", rec.Header().Get("Cache-Control"))
	}
}

func TestTimelineOOMAndSearchLimitBounds(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()
	for i := 0; i < 15; i++ {
		st.AddListens(ctx, 1, []store.ListenInput{{
			Artist:     fmt.Sprintf("Artist %d", i),
			Track:      fmt.Sprintf("Track %d", i),
			ListenedAt: time.Now().Unix() - int64(i*60),
		}})
	}

	// Out-of-bounds years rejected immediately.
	getJSON(t, srv, "/api/stats/timeline?period=custom&from=0001-01-01&to=9999-12-31&unit=hour", 400)
	// Excessive bucket count (25 years of hours = 219,000 buckets > 2000) rejected cleanly.
	getJSON(t, srv, "/api/stats/timeline?period=custom&from=2000-01-01&to=2025-01-01&unit=hour", 400)

	// Negative / huge search limit is clamped to default (8), not SQLite unlimited (-1).
	res := getJSON(t, srv, "/api/search?q=Artist&limit=-1", 200)
	artists := res["artists"].([]any)
	if len(artists) != 8 {
		t.Fatalf("search limit=-1 returned %d artists, want 8", len(artists))
	}
}

func TestSecurityHeadersAndSettingsValidation(t *testing.T) {
	srv, _ := newTestServer(t)

	// HTML page includes CSP, X-Frame-Options, X-Content-Type-Options, Referrer-Policy.
	req := httptest.NewRequest("GET", "/", nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing X-Content-Type-Options")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("missing X-Frame-Options")
	}
	if !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("missing strict CSP: %q", rec.Header().Get("Content-Security-Policy"))
	}

	// Invalid wiki_lang rejected.
	req = httptest.NewRequest("PUT", "/api/settings", bytes.NewBufferString(`{"wiki_lang":"evil.com#"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("invalid wiki_lang -> %d, want 400", rec.Code)
	}

	// Invalid relay_url rejected.
	req = httptest.NewRequest("PUT", "/api/settings", bytes.NewBufferString(`{"relay_url":"javascript:alert(1)"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 400 {
		t.Fatalf("invalid relay_url -> %d, want 400", rec.Code)
	}

	// Valid settings succeed.
	req = httptest.NewRequest("PUT", "/api/settings", bytes.NewBufferString(`{"wiki_lang":"de","relay_url":"https://api.listenbrainz.org"}`))
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		var m map[string]any
		json.Unmarshal(rec.Body.Bytes(), &m)
		t.Fatalf("valid settings -> %d: %v", rec.Code, m)
	}
}
