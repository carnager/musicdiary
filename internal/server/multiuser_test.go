package server

import (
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

func loginUser(t *testing.T, srv *Server, username, pw string) *http.Cookie {
	t.Helper()
	req := httptest.NewRequest("POST", "/api/login", strings.NewReader(fmt.Sprintf(`{"username":%q,"password":%q}`, username, pw)))
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	req.RemoteAddr = "127.0.0.1:12345"
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("login %s failed: %d %s", username, rec.Code, rec.Body.String())
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == sessionCookie {
			return c
		}
	}
	t.Fatal("missing session cookie")
	return nil
}

func authedReq(srv *Server, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host = "diary.local"
	req.Header.Set("Origin", "http://diary.local")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func TestMultiUserAdminAndPermissions(t *testing.T) {
	srv, st := newTestServer(t)

	// Cannot add users while admin account has no password.
	rec := authedReq(srv, "POST", "/api/users", `{"username":"alice","password":"password123"}`, nil)
	if rec.Code != 400 {
		t.Fatalf("creating user without admin password -> %d, want 400", rec.Code)
	}

	// Set admin password and log in.
	st.SetUserPassword(1, HashPassword("adminpass"))
	st.SetSetting("lastfm_key", "supersecretlfm")
	adminCookie := loginUser(t, srv, "me", "adminpass")

	// Create non-admin user alice.
	rec = authedReq(srv, "POST", "/api/users", `{"username":"alice","password":"alicepass"}`, adminCookie)
	if rec.Code != 201 {
		t.Fatalf("create alice -> %d: %s", rec.Code, rec.Body.String())
	}
	var created struct {
		User store.User `json:"user"`
	}
	json.Unmarshal(rec.Body.Bytes(), &created)
	aliceID := created.User.ID

	// Cannot remove password when multiple users exist.
	rec = authedReq(srv, "PUT", "/api/settings", `{"current_password":"adminpass","password":""}`, adminCookie)
	if rec.Code != 400 {
		t.Fatalf("removing password in multi-user mode -> %d, want 400", rec.Code)
	}

	// Login without username is rejected in multi-user mode.
	rec = authedReq(srv, "POST", "/api/login", `{"password":"adminpass"}`, nil)
	if rec.Code != 401 {
		t.Fatalf("login without username in multi-user -> %d, want 401", rec.Code)
	}

	// Log in as alice.
	aliceCookie := loginUser(t, srv, "alice", "alicepass")

	// Alice cannot access /api/users, /api/enrich/retry, or modify server settings.
	if r := authedReq(srv, "GET", "/api/users", "", aliceCookie); r.Code != 403 {
		t.Fatalf("alice GET /api/users -> %d, want 403", r.Code)
	}
	if r := authedReq(srv, "POST", "/api/enrich/retry", "", aliceCookie); r.Code != 403 {
		t.Fatalf("alice POST /api/enrich/retry -> %d, want 403", r.Code)
	}
	if r := authedReq(srv, "PUT", "/api/settings", `{"lastfm_key":"hijack"}`, aliceCookie); r.Code != 403 {
		t.Fatalf("alice PUT server setting -> %d, want 403", r.Code)
	}

	// Alice's /api/settings exposes lastfm_configured=true but NOT lastfm_key.
	r := authedReq(srv, "GET", "/api/settings", "", aliceCookie)
	if r.Code != 200 {
		t.Fatalf("alice GET /api/settings -> %d", r.Code)
	}
	var aliceSettings map[string]any
	json.Unmarshal(r.Body.Bytes(), &aliceSettings)
	if aliceSettings["lastfm_configured"] != true {
		t.Fatalf("expected lastfm_configured=true, got %v", aliceSettings)
	}
	if _, leaked := aliceSettings["lastfm_key"]; leaked {
		t.Fatalf("non-admin settings leaked lastfm_key: %v", aliceSettings)
	}

	// Admin cannot delete themselves or demote the last admin.
	if r := authedReq(srv, "DELETE", "/api/users/1", "", adminCookie); r.Code != 400 {
		t.Fatalf("admin self-delete -> %d, want 400", r.Code)
	}
	if r := authedReq(srv, "PUT", "/api/users/1", `{"is_admin":false}`, adminCookie); r.Code != 400 {
		t.Fatalf("demoting last admin -> %d, want 400", r.Code)
	}

	// Admin can delete alice.
	if r := authedReq(srv, "DELETE", fmt.Sprintf("/api/users/%d", aliceID), "", adminCookie); r.Code != 200 {
		t.Fatalf("delete alice -> %d: %s", r.Code, r.Body.String())
	}
}

func TestMultiUserPublicProfilesCacheAndListenBrainz(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	st.SetUserPassword(1, HashPassword("adminpass"))
	st.SetUserUsername(1, "admin")
	alice, err := st.CreateUser("alice", HashPassword("alicepass"), false)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser("bob", HashPassword("bobpass"), false)
	if err != nil {
		t.Fatal(err)
	}
	st.SetUserPublic(alice.ID, true)
	// bob stays private

	tokAlice, _ := st.CreateToken(alice.ID, "alice-client")
	tokBob, _ := st.CreateToken(bob.ID, "bob-client")

	// ListenBrainz validate-token returns the token owner's username.
	for _, tc := range []struct {
		tok, want string
	}{
		{tokAlice, "alice"},
		{tokBob, "bob"},
	} {
		req := httptest.NewRequest("GET", "/1/validate-token", nil)
		req.Header.Set("Authorization", "Token "+tc.tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		var out map[string]any
		json.Unmarshal(rec.Body.Bytes(), &out)
		if out["valid"] != true || out["user_name"] != tc.want {
			t.Fatalf("validate-token(%s) = %v, want %s", tc.want, out, tc.want)
		}
	}

	// Submit listens via ListenBrainz API for both alice and bob.
	now := time.Now().Unix()
	lbSubmit := func(tok, artist, track string) {
		body := fmt.Sprintf(`{"listen_type":"single","payload":[{"listened_at":%d,"track_metadata":{"artist_name":%q,"track_name":%q}}]}`, now, artist, track)
		req := httptest.NewRequest("POST", "/1/submit-listens", strings.NewReader(body))
		req.Header.Set("Authorization", "Token "+tok)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("lbSubmit %s -> %d: %s", artist, rec.Code, rec.Body.String())
		}
	}
	lbSubmit(tokAlice, "Alice Artist", "Alice Track")
	lbSubmit(tokBob, "Bob Artist", "Bob Track")

	// Public profile (?user=alice) is readable unauthenticated; private (?user=bob) returns 404.
	ovAlice := getJSON(t, srv, "/api/stats/overview?period=all&user=alice", 200)
	if int(ovAlice["current"].(map[string]any)["listens"].(float64)) != 1 {
		t.Fatalf("alice overview = %v", ovAlice)
	}
	getJSON(t, srv, "/api/stats/overview?period=all&user=bob", 404)
	getJSON(t, srv, "/api/stats/overview?period=all&user=nobody", 404)

	// ListenBrainz read endpoints: public alice readable without auth, private bob returns 401.
	lbA := getJSON(t, srv, "/1/user/alice/listen-count", 200)
	if int(lbA["payload"].(map[string]any)["count"].(float64)) != 1 {
		t.Fatalf("alice lb listen-count = %v", lbA)
	}
	getJSON(t, srv, "/1/user/bob/listen-count", 401)
	getJSON(t, srv, "/1/user/nobody/listen-count", 401)

	// Cache isolation: logged-in bob querying /api/stats/top/artists gets Bob Artist, not Alice Artist.
	bobCookie := loginUser(t, srv, "bob", "bobpass")
	aliceCookie := loginUser(t, srv, "alice", "alicepass")

	recA := authedReq(srv, "GET", "/api/stats/top/artists?period=all", "", aliceCookie)
	recB := authedReq(srv, "GET", "/api/stats/top/artists?period=all", "", bobCookie)
	if !strings.Contains(recA.Body.String(), "Alice Artist") || strings.Contains(recA.Body.String(), "Bob Artist") {
		t.Fatalf("alice top artists leaked/wrong: %s", recA.Body.String())
	}
	if !strings.Contains(recB.Body.String(), "Bob Artist") || strings.Contains(recB.Body.String(), "Alice Artist") {
		t.Fatalf("bob top artists leaked/wrong (cache bleed?): %s", recB.Body.String())
	}

	// Artwork always loads even without authentication (including private entities and
	// now-playing-only albums with 0 scrobbles, such as a Navidrome playing_now push).
	srA, _ := st.Search(ctx, alice.ID, "Alice Artist", 1)
	srB, _ := st.Search(ctx, bob.ID, "Bob Artist", 1)
	st.SaveArtistEnrichment(srA.Artists[0].ID, "", "", "", map[string]any{})
	st.SaveArtistEnrichment(srB.Artists[0].ID, "", "", "", map[string]any{})

	imgA := authedReq(srv, "GET", fmt.Sprintf("/img/artist/%d", srA.Artists[0].ID), "", nil)
	if imgA.Code != 200 || !strings.HasPrefix(imgA.Header().Get("Cache-Control"), "public") {
		t.Fatalf("public artist img -> %d cc=%q", imgA.Code, imgA.Header().Get("Cache-Control"))
	}
	imgB := authedReq(srv, "GET", fmt.Sprintf("/img/artist/%d", srB.Artists[0].ID), "", nil)
	if imgB.Code != 200 || !strings.HasPrefix(imgB.Header().Get("Cache-Control"), "public") {
		t.Fatalf("artist img unauthenticated -> %d cc=%q, want 200 public", imgB.Code, imgB.Header().Get("Cache-Control"))
	}

	// Now-playing-only album (0 scrobbles yet) serves placeholder with no-store unauthenticated.
	npBody := `{"listen_type":"playing_now","payload":[{"track_metadata":{"artist_name":"Dismember","track_name":"When Hatred Killed the Light","release_name":"Death Metal","additional_info":{"submission_client":"navidrome"}}}]}`
	npReq := httptest.NewRequest("POST", "/1/submit-listens", strings.NewReader(npBody))
	npReq.Header.Set("Authorization", "Token "+tokAlice)
	npRec := httptest.NewRecorder()
	srv.ServeHTTP(npRec, npReq)
	if npRec.Code != 200 {
		t.Fatalf("playing_now -> %d: %s", npRec.Code, npRec.Body.String())
	}
	np, err := st.NowPlaying(ctx, alice.ID)
	if err != nil || np == nil || np.AlbumID == 0 {
		t.Fatalf("expected now_playing with album_id, got %+v err=%v", np, err)
	}
	imgNP := authedReq(srv, "GET", fmt.Sprintf("/img/album/%d", np.AlbumID), "", nil)
	if imgNP.Code != 200 || imgNP.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("now-playing album img unauthenticated -> %d cc=%q, want 200 no-store", imgNP.Code, imgNP.Header().Get("Cache-Control"))
	}
}

func TestInitialBodyClassMultiUserAndPublic(t *testing.T) {
	srv, st := newTestServer(t)
	st.SetUserPassword(1, HashPassword("adminpass"))
	st.SetUserUsername(1, "admin")
	alice, err := st.CreateUser("alice", HashPassword("alicepass"), false)
	if err != nil {
		t.Fatal(err)
	}
	st.SetUserPublic(alice.ID, true)
	if _, err := st.CreateUser("bob", HashPassword("bobpass"), false); err != nil {
		t.Fatal(err)
	}
	aliceCookie := loginUser(t, srv, "alice", "alicepass")

	for _, tc := range []struct {
		path   string
		cookie *http.Cookie
		want   string
	}{
		{"/", nil, "no-auth no-read no-search"},
		{"/listens", nil, "no-auth no-read no-search"},
		{"/login", nil, "no-auth no-read no-search"},
		{"/u/alice", nil, "no-auth"},
		{"/u/alice/listens", nil, "no-auth"},
		{"/u/bob", nil, "no-auth no-read no-search"},
		{"/u/nobody", nil, "no-auth no-read no-search"},
		{"/", aliceCookie, ""},
		{"/u/alice", aliceCookie, ""},
		{"/u/bob", aliceCookie, "no-search"},
	} {
		req := httptest.NewRequest("GET", tc.path, nil)
		if tc.cookie != nil {
			req.AddCookie(tc.cookie)
		}
		if got := srv.initialBodyClass(req); got != tc.want {
			t.Errorf("initialBodyClass(%s, authed=%v) = %q, want %q", tc.path, tc.cookie != nil, got, tc.want)
		}
	}
}
