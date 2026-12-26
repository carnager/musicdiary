package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestHomeModulePreference(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	if err := st.SetUserPassword(1, HashPassword("password")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("alice", HashPassword("password"), false); err != nil {
		t.Fatal(err)
	}
	me, alice := loginUser(t, s, "me", "password"), loginUser(t, s, "alice", "password")
	check := func(session *http.Cookie, want string) {
		t.Helper()
		for _, url := range []string{"/api/me", "/api/settings"} {
			r := authedReq(s, "GET", url, "", session)
			var got struct {
				Home string `json:"home_module"`
			}
			if r.Code != 200 || json.Unmarshal(r.Body.Bytes(), &got) != nil || got.Home != want {
				t.Fatalf("%s returned %d with home %q, want %q", url, r.Code, got.Home, want)
			}
		}
	}
	check(alice, "music")
	if r := authedReq(s, "PUT", "/api/settings", `{"home_module":"video"}`, alice); r.Code >= 300 {
		t.Fatal(r.Code, r.Body)
	}
	check(alice, "video")
	check(me, "music")
	if r := authedReq(s, "PUT", "/api/settings", `{"home_module":"unknown","username":"changed"}`, alice); r.Code != 400 {
		t.Fatal(r.Code)
	}
	if _, err := st.UserByUsername("alice"); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"music", "video", "music,video"} {
		reopened, err := New(st, s.enr, s.imp, s.rel, s.bak, s.static, "", "", mode)
		if err != nil {
			t.Fatal(err)
		}
		if got := reopened.homeModule(1); got != strings.Split(mode, ",")[0] {
			t.Fatal(mode, got)
		}
		user, err := st.UserByUsername("alice")
		if err != nil {
			t.Fatal(err)
		}
		want := "video"
		if mode == "music" {
			want = "music"
		}
		if got := reopened.homeModule(user.ID); got != want {
			t.Fatalf("mode %s got %s want %s", mode, got, want)
		}
	}
}

func TestVideoHomeAndSearch(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	api := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	api("POST", "history", `[
  {"show":{"title":"First series"},"episode":{"season":1,"number":1},"watched_at":"2025-01-01T10:00:00Z"},
  {"show":{"title":"First series"},"episode":{"season":1,"number":2},"watched_at":"2025-01-02T10:00:00Z"},
  {"movie":{"title":"Example film","ids":{"tmdb":12}},"watched_at":"2025-01-03T10:00:00Z"}
 ]`, 201)
	api("PUT", "library/collection", `{"show":{"title":"First series"},"episode":{"season":1,"number":3}}`, 204)
	api("PUT", "library/watchlist", `{"movie":{"title":"Save for later"}}`, 204)
	api("PUT", "library/ratings", `{"movie":{"ids":{"tmdb":12}},"rating":8}`, 204)
	var shelves map[string][]struct {
		Title, Detail, Source string
		Rating                int
		Progress              *float64
	}
	home := func() {
		t.Helper()
		if err := json.Unmarshal([]byte(api("GET", "home", "", 200)), &shelves); err != nil {
			t.Fatal(err)
		}
	}
	home()
	if len(shelves["next"]) != 1 || shelves["next"][0].Detail != "S01E03" || shelves["next"][0].Source != "library" || len(shelves["recent"]) != 2 || shelves["recent"][0].Rating != 8 || shelves["recent"][1].Detail != "S01E02" || len(shelves["watchlist"]) != 1 {
		t.Fatal(shelves)
	}
	token := videoDevice(t, s, false)
	diaryRequest(t, s, "POST", "/trakt/scrobble/pause", `{"show":{"title":"First series"},"episode":{"season":1,"number":3},"progress":42}`, token, 201)
	home()
	if len(shelves["next"]) != 0 || len(shelves["progress"]) != 1 || shelves["progress"][0].Progress == nil || *shelves["progress"][0].Progress != 42 {
		t.Fatal(shelves)
	}
	if got := api("GET", "titles?q=EXAMPLE", "", 200); !strings.Contains(got, `"total":1`) || !strings.Contains(got, "Example film") {
		t.Fatal(got)
	}
	if got := api("GET", "titles?q=first&offset=2", "", 200); !strings.Contains(got, `"total":3`) || strings.Count(got, `"title":`) != 1 {
		t.Fatal(got)
	}
	api("GET", "titles?q=first&offset=-1", "", 400)
	api("GET", "titles?q=", "", 400)
}

func TestManualCompletionAndSeasonLogging(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	token := videoDevice(t, s, false)
	const show = `"show":{"title":"First series","ids":{"tmdb":11}}`
	const pilot = show + `,"episode":{"season":1,"number":1}`
	const second = show + `,"episode":{"season":1,"number":2}`
	pause := func(item string) {
		t.Helper()
		diaryRequest(t, s, "POST", "/trakt/scrobble/pause", "{"+item+`,"progress":37}`, token, 201)
	}
	log := func(path, body string) map[string]int {
		t.Helper()
		var got map[string]int
		data := diaryRequest(t, s, "POST", "/api/video/history"+path, body, "", 201)
		if err := json.Unmarshal([]byte(data), &got); err != nil {
			t.Fatal(err)
		}
		return got
	}
	positions := func() string { return strings.TrimSpace(diaryRequest(t, s, "GET", "/api/video/progress", "", "", 200)) }
	pause(pilot)
	log("", "[{"+pilot+`,"watched_at":"2020-04-04T00:00:00Z"}]`)
	if positions() == "[]" {
		t.Fatal("backdated watch cleared a later resume point")
	}
	now := time.Now().UTC().Format(time.RFC3339)
	log("", "[{"+pilot+`,"watched_at":"`+now+`"}]`)
	if positions() != "[]" {
		t.Fatal("manual completion left a resume point")
	}
	pause(second)
	now = time.Now().UTC().Format(time.RFC3339)
	batch := fmt.Sprintf(`[{%s,"watched_at":%q},{%s,"watched_at":%q}]`, pilot, now, second, now)
	got := log("?unwatched=1", batch)
	if got["episodes"] != 1 || got["history_id"] < 1 || positions() != "[]" {
		t.Fatal(got, positions())
	}
	if retry := log("?unwatched=1", batch); retry["episodes"] != 0 {
		t.Fatal(retry)
	}
	info := getJSON(t, s, fmt.Sprintf("/api/video/title/history/%d", got["history_id"]), 200)
	if len(info["episodes"].([]any)) != 2 {
		t.Fatal(info)
	}
	for _, path := range []string{"titles?kind=show", "titles?kind=show&q=series"} {
		if data := getJSON(t, s, "/api/video/"+path, 200); data["total"] != float64(1) || data["events"].([]any)[0].(map[string]any)["kind"] != "show" {
			t.Fatal(data)
		}
	}
	if data := getJSON(t, s, "/api/video/titles?kind=movie", 200); data["total"] != float64(0) {
		t.Fatal(data)
	}
}
