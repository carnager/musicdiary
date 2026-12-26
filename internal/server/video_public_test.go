package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVideoProfileSharing(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	if err := st.SetUserPassword(1, HashPassword("password")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("alice", HashPassword("alicepass"), false); err != nil {
		t.Fatal(err)
	}
	admin := loginUser(t, s, "me", "password")
	alice := loginUser(t, s, "alice", "alicepass")
	save := func(body string) {
		t.Helper()
		if r := authedReq(s, "PUT", "/api/settings", body, alice); r.Code != 200 {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	const page = "/api/video/public/alice"
	const me = "/api/me?user=alice&module=video"
	save(`{"public":"1"}`)
	if getJSON(t, s, me, 200)["can_read"] != false || getJSON(t, s, "/api/me?user=alice", 200)["can_read"] != true {
		t.Fatal("music profile changed video visibility")
	}
	if got, unknown := diaryRequest(t, s, "GET", page, "", "", 404), diaryRequest(t, s, "GET", "/api/video/public/missing", "", "", 404); got != unknown {
		t.Fatal("private user disclosed")
	}
	body := `[
	{"movie":{"title":"Ocean","ids":{"tmdb":37}},"watched_at":"2025-01-03T23:30:25Z"},
	{"movie":{"title":"Ocean","ids":{"tmdb":37}},"watched_at":"2024-01-03T12:30:25Z"},
	{"show":{"title":"Tides"},"episode":{"season":1,"number":1,"title":"Waves"},"watched_at":"2025-01-02T12:00:00Z"},
	{"show":{"title":"Tides"},"episode":{"season":1,"number":2},"watched_at":"2025-01-03T12:00:00Z"}]`
	if r := authedReq(s, "POST", "/api/video/history", body, alice); r.Code != 201 {
		t.Fatal(r.Body)
	}
	if r := authedReq(s, "POST", "/api/video/history", `[{"movie":{"title":"Private account"},"watched_at":"2025-01-03T12:00:00Z"}]`, admin); r.Code != 201 {
		t.Fatal(r.Body)
	}
	for _, item := range []string{`{"movie":{"title":"Private list"}}`, `{"show":{"title":"Tides"},"episode":{"season":1,"number":2,"title":"Private metadata"}}`} {
		if r := authedReq(s, "PUT", "/api/video/library/watchlist", item, alice); r.Code != 204 {
			t.Fatal(r.Code, r.Body)
		}
	}
	save(`{"video_public":"1","public":"0","timezone":"Europe/Berlin"}`)
	if getJSON(t, s, me, 200)["can_read"] != true || getJSON(t, s, "/api/me?user=alice", 200)["can_read"] != false {
		t.Fatal("video profile changed music visibility")
	}
	data := diaryRequest(t, s, "GET", page, "", "", 200)
	if got := authedReq(s, "GET", page, "", admin); got.Body.String() != data || got.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(got.Body)
	}
	for _, exclude := range []string{"Private", "ids", "23:30", "rating", "progress", "watchlist", "tracking", "token"} {
		if strings.Contains(data, exclude) {
			t.Fatalf("leaked %q in %s", exclude, data)
		}
	}
	for _, want := range []string{`"date":"2025-01-04"`, `"movies":1`, `"episodes":2`, `"shows":1`, `"watches":4`, "S01E01 · Waves"} {
		if !strings.Contains(data, want) {
			t.Fatalf("missing %s in %s", want, data)
		}
	}
	for _, tab := range []string{"movies", "shows"} {
		data := diaryRequest(t, s, "GET", page+"?tab="+tab, "", "", 200)
		if !strings.Contains(data, `"plays":2`) || !strings.Contains(data, `"total":1`) {
			t.Fatal(data)
		}
	}
	for query, want := range map[string]int{"?watch=1": 2, "?watch=3": 2, "?kind=movie": 2, "?q=waves": 1, "?q=private": 0} {
		if got := getJSON(t, s, page+query, 200); got["total"] != float64(want) {
			t.Fatal(query, got)
		}
	}
	diaryRequest(t, s, "GET", page+"?watch=5", "", "", 404)
	diaryRequest(t, s, "GET", "/api/video/public/me", "", "", 404)
	diaryRequest(t, s, "GET", page+"?offset=-1", "", "", 400)
	diaryRequest(t, s, "GET", "/api/video/history?user=alice", "", "", 401)
	diaryRequest(t, s, "GET", "/api/listens?user=alice&module=video", "", "", 404)
	save(`{"video_public":"0"}`)
	diaryRequest(t, s, "GET", page, "", "", 404)
}

func TestVideoOnlyPublicPoster(t *testing.T) {
	s, st := newModuleServer(t, "video")
	dir := filepath.Join(filepath.Dir(s.tmpDir), "images", "tmdb")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	cache := func(url, data string) {
		file := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(url))))
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cache("https://api.themoviedb.org/3/movie/37?language=de-DE", `{"id":37,"poster_path":"/cover.jpg","title":"Meer"}`)
	cache("https://image.tmdb.org/t/p/w342/cover.jpg", "cached poster")
	diaryRequest(t, s, "POST", "/api/video/history", `[
	{"movie":{"title":"Ocean","ids":{"tmdb":37}},"watched_at":"2025-01-03T23:30:25Z"},
	{"movie":{"title":"Ocean","ids":{"tmdb":37}},"watched_at":"2024-01-03T23:30:25Z"}]`, "", 201)
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"1","tmdb_language":"de-DE","password":"password"}`, "", 200)
	const page = "/api/video/public/me"
	if got := diaryRequest(t, s, "GET", page, "", "", 200); strings.Count(got, `"poster":1`) != 2 {
		t.Fatal(got)
	}
	if got := diaryRequest(t, s, "GET", page+"/poster/1", "", "", 200); got != "cached poster" {
		t.Fatal(got)
	}
	diaryRequest(t, s, "GET", page+"/poster/cover.jpg", "", "", 404)
	diaryRequest(t, s, "GET", "/api/video/poster/cover.jpg", "", "", 401)
	music, err := New(st, s.enr, s.imp, s.rel, s.bak, s.static, "", s.tmpDir, "music")
	if err != nil {
		t.Fatal(err)
	}
	diaryRequest(t, music, "GET", page, "", "", 404)
	if err := s.video.SetPublic(1, false, false); err != nil {
		t.Fatal(err)
	}
	diaryRequest(t, s, "GET", page+"/poster/1", "", "", 404)
}
