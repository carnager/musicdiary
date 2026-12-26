package server

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func videoDevice(t *testing.T, s *Server, library bool) string {
	t.Helper()
	post := func(path, body string) map[string]any {
		t.Helper()
		var response map[string]any
		if err := json.Unmarshal([]byte(diaryRequest(t, s, "POST", "/trakt/oauth/device/"+path, body, "", 200)), &response); err != nil {
			t.Fatal(err)
		}
		return response
	}
	grant := post("code", `{"client_id":"test"}`)
	diaryRequest(t, s, "POST", "/api/video/devices", fmt.Sprintf(`{"user_code":%q,"library":%t}`, grant["user_code"], library), "", 204)
	return post("token", fmt.Sprintf(`{"client_id":"test","code":%q}`, grant["device_code"]))["access_token"].(string)
}

func TestVideoLibrarySync(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	restricted := videoDevice(t, s, false)
	for _, path := range []string{"sync/watchlist", "sync/watched/shows", "users/me/stats", "users/settings"} {
		diaryRequest(t, s, "GET", "/trakt/"+path, "", restricted, 403)
	}
	diaryRequest(t, s, "POST", "/trakt/sync/collection", `{}`, restricted, 403)
	token := videoDevice(t, s, true)
	sync := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/trakt/sync/"+path, body, token, status)
	}
	const film = `{"movie":{"title":"First","year":2008,"ids":{"imdb":"tt1234","tmdb":12}}}`
	const ids = `{"movies":[{"ids":{"tmdb":12}}]}`
	diaryRequest(t, s, "PUT", "/api/video/library/watchlist", film, "", 204)
	if got := sync("POST", "watchlist", ids, 201); !strings.Contains(got, `"existing":{"episodes":0,"movies":1`) {
		t.Fatal(got)
	}
	sync("POST", "ratings", `{"movies":[{"rating":9,"ids":{"tmdb":12}}]}`, 201)
	sync("POST", "ratings", `{"movies":[{"rating":5,"ids":{"imdb":"tt1234"}}]}`, 201)
	sync("POST", "ratings", `{"movies":[{"rating":8,"ids":{"tmdb":12}},{"rating":11,"ids":{"tmdb":42}}]}`, 400)
	if got := sync("GET", "ratings/movies", "", 200); !strings.Contains(got, `"rating":5`) || !strings.Contains(got, `"title":"First"`) || strings.Count(got, `"rating":`) != 1 {
		t.Fatal(got)
	}
	info := getJSON(t, s, "/api/video/title/library/1", 200)
	if info["rating"] != float64(5) || info["watchlist"] != true {
		t.Fatal(info)
	}
	sync("POST", "watchlist/remove", ids, 200)
	if got := sync("GET", "watchlist", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	const group = `{"shows":[{"title":"Local show","ids":{"tmdb":14},"seasons":[{"number":1,"episodes":[{"number":3},{"number":2}]}]}]}`
	sync("POST", "collection", group, 201)
	sync("POST", "history", group, 201)
	for _, path := range []string{"collection/shows", "watched/shows"} {
		got := sync("GET", path, "", 200)
		if !strings.Contains(got, `"title":"Local show"`) || strings.Index(got, `"number":2`) > strings.Index(got, `"number":3`) || strings.Count(got, `"number"`) != 3 {
			t.Fatal(got)
		}
	}
	sync("GET", "ratings/movies?limit=-1", "", 400)
	sync("POST", "collection/remove", group, 200)
	if got := sync("GET", "collection/shows", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}

func TestVideoTitleAndStatistics(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	call("POST", "history", `[
  {"movie":{"title":"Film","ids":{"imdb":"tt123","tmdb":42}},"watched_at":"2025-03-29T13:00:00Z"},
  {"movie":{"ids":{"tmdb":42}},"watched_at":"2025-03-30T12:00:00Z"},
  {"show":{"title":"Series"},"episode":{"season":2,"number":1},"watched_at":"2025-04-01T10:00:00Z"}
 ]`, 201)
	call("PATCH", "history/3", `{"watched_at":"2025-03-31T12:00:00Z"}`, 204)
	call("PATCH", "history/3", `{"watched_at":"2200-01-01T12:00:00Z"}`, 400)
	call("PUT", "library/collection", `{"show":{"title":"Series"},"episode":{"season":2,"number":2}}`, 204)
	call("PUT", "library/ratings", `{"show":{"title":"Series"},"rating":8}`, 204)
	call("PUT", "library/collection", `{"show":{"title":"Series"}}`, 400)
	info := getJSON(t, s, "/api/video/title/history/3", 200)
	if info["series"].(map[string]any)["rating"] != float64(8) || len(info["episodes"].([]any)) != 2 {
		t.Fatal(info)
	}
	stats := getJSON(t, s, "/api/video/stats?period=month&date=2025-03-01", 200)
	if stats["total_plays"] != float64(3) || stats["longest_streak"] != float64(3) || stats["rewatches"] != float64(1) || len(stats["buckets"].([]any)) != 31 {
		t.Fatal(stats)
	}
	results := getJSON(t, s, "/api/diary?module=video&period=all&q=FiLm&kind=movie", 200)
	if len(results["events"].([]any)) != 2 {
		t.Fatal(results)
	}
	if result := getJSON(t, s, "/api/video/library/collection?kind=episode&q=s02e02", 200); result["total"] != float64(1) {
		t.Fatal(result)
	}
	token := videoDevice(t, s, false)
	diaryRequest(t, s, "POST", "/trakt/scrobble/pause", `{"movie":{"ids":{"tmdb":42}},"progress":37.5}`, token, 201)
	call("POST", "finish/history/1", "", 204)
	if got := call("GET", "progress", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	if title := getJSON(t, s, "/api/video/title/history/1", 200); len(title["watches"].([]any)) != 3 {
		t.Fatal(title)
	}
	call("GET", "title/progress/1", "", 404)
}

func TestVideoBackup(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	token := videoDevice(t, s, true)
	diaryRequest(t, s, "POST", "/trakt/scrobble/start", `{"movie":{"title":"Paused"},"progress":0}`, token, 201)
	diaryRequest(t, s, "POST", "/api/video/history", `[{"movie":{"title":"Movie"},"watched_at":"2020-03-11T00:00:00Z"}]`, "", 201)
	for list, body := range map[string]string{
		"collection": `{"show":{"title":"Show"},"episode":{"season":1,"number":1}}`,
		"ratings":    `{"show":{"title":"Show"},"rating":9}`,
		"watchlist":  `{"movie":{"title":"Next"}}`,
	} {
		diaryRequest(t, s, "PUT", "/api/video/library/"+list, body, "", 204)
	}
	data := diaryRequest(t, s, "GET", "/api/video/backup", "", "", 200)
	dest, _ := newModuleServer(t, "video")
	restore := func() map[string]int {
		var counts map[string]int
		if err := json.Unmarshal([]byte(diaryRequest(t, dest, "POST", "/api/video/import", data, "", 201)), &counts); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	got := restore()
	for _, k := range []string{"collection", "movies", "progress", "ratings", "watchlist"} {
		if got[k] != 1 {
			t.Fatal(got)
		}
	}
	if got := restore(); got["skipped"] != 5 {
		t.Fatal(got)
	}
	// Row IDs are local to each installation.
	for path, want := range map[string]string{
		"history":            `"watched_at":"2020-03-11T00:00:00Z"`,
		"progress":           `"progress":0`,
		"library/ratings":    `"rating":9`,
		"library/collection": `"detail":"S01E01"`,
		"library/watchlist":  `"title":"Next"`,
	} {
		if got := diaryRequest(t, dest, "GET", "/api/video/"+path, "", "", 200); !strings.Contains(got, want) {
			t.Fatal(path, got)
		}
	}
	if got := diaryRequest(t, dest, "GET", "/api/video/devices", "", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}

func TestVideoMixedIDsAndFilters(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	token := videoDevice(t, s, false)
	const film = `{"title":"Same title","year":2024,"ids":{"imdb":"tt456","tmdb":12}}`
	const other = `{"title":"Same title","year":2024,"ids":{"tmdb":34}}`
	for _, item := range []string{film, other} {
		diaryRequest(t, s, "PUT", "/api/video/library/collection", `{"movie":`+item+`}`, "", 204)
	}
	diaryRequest(t, s, "POST", "/trakt/scrobble/start", `{"movie":`+film+`,"progress":2}`, token, 201)
	diaryRequest(t, s, "POST", "/trakt/scrobble/stop", `{"movie":{"ids":{"tmdb":12}},"progress":99}`, token, 201)
	diaryRequest(t, s, "POST", "/trakt/scrobble/stop", `{"movie":{"ids":{"imdb":"tt456"}},"progress":99}`, token, 409)
	if got := diaryRequest(t, s, "GET", "/trakt/sync/playback", "", token, 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
	for status, id := range map[string]int{"watched": 1, "unwatched": 2} {
		data := getJSON(t, s, "/api/video/library/collection?status="+status, 200)
		if data["total"] != float64(1) || data["events"].([]any)[0].(map[string]any)["id"] != float64(id) {
			t.Fatal(data)
		}
	}
	diaryRequest(t, s, "POST", "/trakt/sync/history/remove", `{"movies":[{"ids":{"tmdb":12}}]}`, token, 200)
	if got := diaryRequest(t, s, "GET", "/api/video/history", "", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}

func TestTVTrackingAndRestore(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	call("POST", "history", `[{"show":{"title":"First","ids":{"tmdb":12}},"episode":{"season":1,"number":2},"watched_at":"2020-03-11T00:00:00Z"}]`, 201)
	call("PUT", "library/collection", `{"show":{"title":"First","ids":{"tmdb":12}},"episode":{"season":1,"number":3}}`, 204)
	call("PUT", "library/watchlist", `{"movie":{"title":"Film"}}`, 204)
	call("PUT", "tracking/library/2", `{"state":"paused"}`, 400)
	call("PUT", "tracking/history/1", `{"state":"invalid"}`, 400)
	call("PUT", "tracking/history/2", `{"state":"paused"}`, 404)
	check := func(state string, n int) {
		t.Helper()
		got := call("GET", "tracking", "", 200)
		if !strings.Contains(got, `"state":"`+state+`"`) || !strings.Contains(got, `"watched":1`) {
			t.Fatal(got)
		}
		home := getJSON(t, s, "/api/video/home", 200)
		if len(home["next"].([]any)) != n || len(home["recent"].([]any)) != 1 {
			t.Fatal(home)
		}
		if got := getJSON(t, s, "/api/video/calendar", 200); got["tracked"] != float64(n+1) {
			t.Fatal(got)
		}
	}
	check("watching", 1)
	call("PUT", "tracking/history/1", `{"state":"paused"}`, 204)
	check("paused", 0)
	backup := call("GET", "backup", "", 200)
	s, _ = newModuleServer(t, "video")
	if got := call("POST", "import", backup, 201); !strings.Contains(got, `"tracking":1`) {
		t.Fatal(got)
	}
	check("paused", 0)
	call("PUT", "tracking/history/1", `{"state":"dropped"}`, 204)
	call("POST", "import", backup, 201)
	check("dropped", 0)
	call("PUT", "tracking/history/1", `{"state":"auto"}`, 204)
	check("watching", 1)
}

func TestWatchlistCompletionRule(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	count := func(want int) {
		t.Helper()
		if got := getJSON(t, s, "/api/video/library/watchlist", 200); got["total"] != float64(want) {
			t.Fatal(got)
		}
	}
	for _, title := range []string{"Default", "Done", "Logged", "Imported", "Device"} {
		call("PUT", "library/watchlist", `{"movie":{"title":"`+title+`"}}`, 204)
	}
	call("POST", "finish/library/1", "", 204)
	count(5)
	call("PUT", "preferences", `{"auto_watchlist":true}`, 200)
	call("POST", "history", `[{"movie":{"title":"Done"},"watched_at":"2020-03-11T00:00:00Z"}]`, 201)
	now := time.Now().UTC().Format(time.RFC3339)
	call("POST", "import", `[{"movie":{"title":"Imported"},"watched_at":"`+now+`"}]`, 201)
	count(5)
	if got := call("POST", "finish/library/2?link=1", "", 200); !strings.Contains(got, `"history_id":4`) {
		t.Fatal(got)
	}
	count(4)
	call("POST", "history", `[{"movie":{"title":"Logged"},"watched_at":"`+now+`"}]`, 201)
	count(3)
	token := videoDevice(t, s, false)
	diaryRequest(t, s, "POST", "/trakt/scrobble/stop", `{"movie":{"title":"Device"},"progress":99}`, token, 201)
	count(2)
	call("GET", "title/library/4", "", 200)
	call("GET", "title/library/1", "", 200)
}
