package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

func diaryRequest(t *testing.T, s *Server, method, path, body, bearer string, code int) string {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != code {
		t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, code, w.Body.String())
	}
	return w.Body.String()
}

func TestModulesAndTimeline(t *testing.T) {
	s, st := newTestServer(t)
	diaryRequest(t, s, "GET", "/api/video/history", "", "", 404)
	for _, spec := range []string{"", "music,music", "books"} {
		if _, err := New(st, s.enr, s.imp, s.rel, s.bak, s.static, "", "", spec); err == nil {
			t.Fatalf("accepted %q", spec)
		}
	}
	reopen := func(modules string) *Server {
		server, err := New(st, s.enr, s.imp, s.rel, s.bak, s.static, "", "", modules)
		if err != nil {
			t.Fatal(err)
		}
		return server
	}
	at := time.Date(2025, 3, 7, 23, 30, 0, 0, time.UTC)
	if err := st.SetUserTimezone(1, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddListens(context.Background(), 1, []store.ListenInput{
		{Track: "First", Artist: "Artist", ListenedAt: at.Unix()},
		{Track: "Second", Artist: "Artist", ListenedAt: at.Unix()},
	}); err != nil {
		t.Fatal(err)
	}
	s = reopen("video")
	diaryRequest(t, s, "GET", "/api/listens", "", "", 404)
	diaryRequest(t, s, "GET", "/1/validate-token", "", "", 404)
	body := `[
 {"movie":{"title":"First movie"},"watched_at":"2025-03-07T23:30:00Z"},
 {"show":{"title":"Series"},"episode":{"season":0,"number":2},"watched_at":"2025-03-07T23:30:00Z"},
 {"movie":{"title":"First movie"},"watched_at":"2024-01-03T02:03:04Z"}]`
	diaryRequest(t, s, "POST", "/api/video/history", body, "", 201)
	backup := diaryRequest(t, s, "GET", "/api/video/history", "", "", 200)
	if !json.Valid([]byte(backup)) {
		t.Fatal(backup)
	}
	if got := diaryRequest(t, s, "POST", "/api/video/history", backup, "", 201); strings.TrimSpace(got) != `{"episodes":0,"movies":0}` {
		t.Fatal(got)
	}
	diaryRequest(t, s, "POST", "/api/video/history", `[{"movie":{"title":"bad batch"},"watched_at":"2024-01-02T00:00:00Z"},{"episode":{},"watched_at":"2024-01-01T00:00:00Z"}]`, "", 400)
	s = reopen("music")
	diaryRequest(t, s, "GET", "/api/diary?module=video", "", "", 404)
	s = reopen("music,video")
	var titles []string
	var page struct {
		Events []diary.Event
		Next   string
		Totals map[string]int
	}
	for {
		data := diaryRequest(t, s, "GET", "/api/diary?period=all&limit=1&before="+url.QueryEscape(page.Next), "", "", 200)
		if err := json.Unmarshal([]byte(data), &page); err != nil {
			t.Fatal(err)
		}
		if len(page.Events) != 1 || page.Totals["track"] != 2 || page.Totals["movie"] != 2 || page.Totals["episode"] != 1 {
			t.Fatal(data)
		}
		titles = append(titles, page.Events[0].Title)
		if page.Next == "" {
			break
		}
		if len(titles) > 5 {
			t.Fatal("cursor did not advance")
		}
	}
	if got := strings.Join(titles, ","); got != "Series,First movie,Second,First,First movie" {
		t.Fatal(got)
	}
	day := getJSON(t, s, "/api/diary?module=video&period=day&date=2025-03-08", 200)
	if len(day["events"].([]any)) != 2 {
		t.Fatal(day)
	}
	getJSON(t, s, "/api/diary?before=oops", 400)
}

func TestVideoDevicesAndPlayback(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	call := func(method, path, body, token string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/trakt/"+path, body, token, status)
	}
	post := func(path, body string, status int) map[string]any {
		t.Helper()
		var result map[string]any
		if err := json.Unmarshal([]byte(call("POST", path, body, "", status)), &result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	grant := post("oauth/device/code", `{"client_id":"Cinnamon"}`, 200)
	exchange := fmt.Sprintf(`{"code":%q,"client_id":"Cinnamon"}`, grant["device_code"])
	post("oauth/device/token", exchange, 400)
	approval := fmt.Sprintf(`{"user_code":%q}`, grant["user_code"])
	diaryRequest(t, s, "POST", "/api/video/devices", approval, "", 204)
	diaryRequest(t, s, "POST", "/api/video/devices", approval, "", 400)
	post("oauth/device/token", strings.Replace(exchange, "Cinnamon", "other", 1), 401)
	tokens := post("oauth/device/token", exchange, 200)
	post("oauth/device/token", exchange, 401)
	token := tokens["access_token"].(string)
	music, err := st.CreateToken(1, "music")
	if err != nil {
		t.Fatal(err)
	}
	call("GET", "sync/history", "", music, 401)
	call("GET", "sync/history", "", "", 401)
	if got := diaryRequest(t, s, "GET", "/1/validate-token", "", token, 200); !strings.Contains(got, `"valid":false`) {
		t.Fatal(got)
	}
	movie := `{"movie":{"title":"Film","ids":{"tmdb":12}},"progress":`
	call("POST", "scrobble/start", movie+"0}", token, 201)
	call("POST", "scrobble/pause", movie+"42}", token, 201)
	call("POST", "scrobble/stop", movie+"79}", token, 201)
	if got := call("GET", "sync/playback", "", token, 200); !strings.Contains(got, `"progress":79`) {
		t.Fatal(got)
	}
	if got := call("GET", "sync/history", "", token, 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	call("POST", "scrobble/stop", movie+"95}", token, 201)
	call("POST", "scrobble/stop", movie+"95}", token, 409)
	call("POST", "scrobble/start", movie+"101}", token, 400)
	if got := call("GET", "sync/playback", "", token, 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	call("POST", "scrobble/stop", `{"episode":{"ids":{"tvdb":1234}},"progress":100}`, token, 201)
	group := `{"shows":[{"ids":{"tmdb":10},"seasons":[{"number":2,"episodes":[{"number":4},{"number":5}]}]}]}`
	call("POST", "sync/history", group, token, 201)
	var episodes []struct{ Episode struct{ Number int } }
	if err := json.Unmarshal([]byte(call("GET", "sync/history/episodes?limit=2", "", token, 200)), &episodes); err != nil || len(episodes) != 2 || episodes[0].Episode.Number != 5 || episodes[1].Episode.Number != 4 {
		t.Fatal(episodes, err)
	}
	call("POST", "sync/history/remove", group, token, 200)
	if got := call("GET", "sync/history/episodes", "", token, 200); !strings.Contains(got, `"tvdb":1234`) || strings.Contains(got, "season") {
		t.Fatal(got)
	}
	refresh := fmt.Sprintf(`{"grant_type":"refresh_token","client_id":"Cinnamon","refresh_token":%q}`, tokens["refresh_token"])
	rotated := post("oauth/token", refresh, 200)
	post("oauth/token", refresh, 401)
	call("GET", "sync/history", "", token, 401)
	token = rotated["access_token"].(string)
	call("GET", "sync/history", "", token, 200)
	diaryRequest(t, s, "DELETE", "/api/video/devices/1", "", "", 204)
	call("GET", "sync/history", "", token, 401)
}

func TestVideoPrivate(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	if err := st.SetUserPublic(1, true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPassword(1, HashPassword("password")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("alice", HashPassword("alicepass"), false); err != nil {
		t.Fatal(err)
	}
	admin := loginUser(t, s, "me", "password")
	alice := loginUser(t, s, "alice", "alicepass")
	body := `[{"movie":{"title":"Private movie"},"watched_at":"2025-02-02T00:00:00Z"}]`
	if r := authedReq(s, "POST", "/api/video/history", body, admin); r.Code != 201 {
		t.Fatal(r.Body)
	}
	tok, _ := st.CreateToken(1, "LB")
	for _, path := range []string{"/api/diary?period=all&user=me", "/api/video/history?user=me", "/api/video/progress", "/api/video/devices", "/api/video/stats", "/api/video/home", "/api/video/calendar", "/api/video/titles?q=private", "/api/video/library/ratings", "/api/video/backup"} {
		diaryRequest(t, s, "GET", path, "", "", 401)
		diaryRequest(t, s, "GET", path, "", tok, 403)
		if r := authedReq(s, "GET", path, "", alice); r.Code != 200 || strings.Contains(r.Body.String(), "Private movie") {
			t.Fatal(r.Body)
		}
	}
	for method, path := range map[string]string{"GET": "title/history/1", "POST": "finish/history/1", "PATCH": "history/1"} {
		if r := authedReq(s, method, "/api/video/"+path, `{"watched_at":"2025-02-01T00:00:00Z"}`, alice); r.Code != 404 {
			t.Fatal(method, r.Code)
		}
	}
	if r := authedReq(s, "DELETE", "/api/video/history/1", "", alice); r.Code != 404 {
		t.Fatal(r.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/video/history", strings.NewReader(body))
	req.AddCookie(admin)
	req.Header.Set("Origin", "https://other.invalid")
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross origin write: %d", rec.Code)
	}
	if r := authedReq(s, "DELETE", "/api/video/history/1", "", admin); r.Code != 204 {
		t.Fatal(r.Code)
	}
}
