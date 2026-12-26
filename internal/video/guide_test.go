package video

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestSeasonGuideAndCalendar(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "video.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if err := st.SetSetting("tmdb_token", "test"); err != nil {
		t.Fatal(err)
	}
	v, err := New(st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	v.tmdb = mockTMDB(t, func(r *http.Request) (int, string) {
		calls++
		switch r.URL.Path {
		case "/3/tv/19":
			return 200, `{"id":19,"name":"Show","seasons":[{"season_number":1,"name":"First","poster_path":"/one.jpg"},{"season_number":0,"name":"Specials"}]}`
		case "/3/tv/19/season/1":
			return 200, `{"season_number":1,"episodes":[{"id":33,"episode_number":3,"name":"Future","air_date":"2099-01-19"},{"id":32,"episode_number":2,"name":"Second","air_date":"2020-03-19","runtime":46},{"id":31,"episode_number":1,"name":"Pilot","air_date":"2020-03-15"}]}`
		case "/3/tv/19/season/0":
			return 200, `{"season_number":0,"episodes":[{"id":30,"episode_number":1,"air_date":"2020-03-18"}]}`
		case "/3/movie/20":
			return 200, `{"id":20,"title":"Film","release_date":"2020-03-17"}`
		default:
			t.Fatalf("unexpected request %s", r.URL.Path)
		}
		return 500, ""
	})
	uid := int64(1)
	routes := http.NewServeMux()
	routes.HandleFunc("GET /guide/{source}/{id}", func(w http.ResponseWriter, r *http.Request) { v.guide(w, r, uid) })
	routes.HandleFunc("GET /calendar", func(w http.ResponseWriter, r *http.Request) { v.calendar(w, r, uid) })
	routes.HandleFunc("GET /home", func(w http.ResponseWriter, r *http.Request) { v.home(w, r, uid) })
	get := func(path string, status int, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}
	show := &Item{Title: "Show", IDs: IDs{TMDB: 19}}
	watch := Watch{Media: Media{Show: show, Episode: &Item{Number: 1, Season: 1, IDs: IDs{TMDB: 31}}}}
	if _, err := v.record(t.Context(), uid, []Watch{watch}, logWatch); err != nil {
		t.Fatal(err)
	}
	if _, err := v.changeList(t.Context(), uid, "watchlist", []change{{Media: Media{Movie: &Item{Title: "Film", IDs: IDs{TMDB: 20}}}}}, false); err != nil {
		t.Fatal(err)
	}
	var month struct {
		Pending []string
		Tracked int
		Events  []release
	}
	get("/calendar?month=bad", 400, nil)
	get("/calendar?month=2020-03", 200, &month)
	if calls != 0 || len(month.Pending) != 2 || len(month.Events) != 0 {
		t.Fatal(calls, month)
	}
	// TV progress can populate an uncached guide from an episode reference
	// without first opening the series. Only the summary travels to the page.
	get("/guide/library/1?progress=1", 404, nil)
	var progress showProgress
	get("/guide/history/1?progress=1", 200, &progress)
	if calls != 3 || progress.Ref != "history/1" || !progress.Guide || progress.Stale ||
		progress.Watched != 1 || progress.Aired != 2 || progress.Minutes != 46 ||
		progress.Next == nil || progress.Next.Number != 2 || progress.Upcoming == nil || progress.Upcoming.Number != 3 {
		t.Fatal(calls, progress)
	}
	var result struct {
		Guide schedule
		Stale bool
	}
	get("/guide/history/1", 200, &result)
	if len(result.Guide.Seasons) != 2 || result.Guide.Seasons[1].Image != "/api/video/poster/one.jpg" || result.Guide.Seasons[1].Episodes[1].Runtime != 46 {
		t.Fatal(result)
	}
	get("/guide/library/1?sync=1", 200, nil)
	get("/guide/history/1", 200, nil)
	get("/calendar?month=2020-03", 200, &month)
	if calls != 4 || len(month.Pending) != 0 || len(month.Events) != 3 || !month.Events[0].Watched || month.Events[1].Title != "Film" || month.Events[2].Name != "Second" {
		t.Fatal(calls, month)
	}
	var home struct{ Next []card }
	get("/home", 200, &home)
	if len(home.Next) != 1 || !home.Next[0].Series || home.Next[0].Number != 2 || !strings.Contains(home.Next[0].Detail, "Second") {
		t.Fatal(home)
	}
	watch.Episode = &Item{Number: 2, Season: 1, IDs: IDs{TMDB: 32}}
	if _, err := v.record(t.Context(), uid, []Watch{watch}, logUnwatched); err != nil {
		t.Fatal(err)
	}
	progress = showProgress{}
	get("/guide/history/1?progress=1", 200, &progress)
	if calls != 4 || !progress.CaughtUp || progress.Next != nil || progress.Watched != 2 {
		t.Fatal(calls, progress)
	}
	get("/home", 200, &home)
	if len(home.Next) != 0 {
		t.Fatalf("suggested unaired episode: %v", home)
	}
	get("/calendar?month=2020-03", 200, &month)
	if !month.Events[2].Watched {
		t.Fatal(month)
	}
	other, err := st.CreateUser("alice", "", false)
	if err != nil {
		t.Fatal(err)
	}
	uid = other.ID
	get("/guide/history/1?progress=1", 404, nil)
	get("/guide/history/1", 404, nil)
	get("/calendar?month=2020-03", 200, &month)
	if len(month.Events) != 0 || month.Tracked != 0 {
		t.Fatal(month)
	}
	if _, err := v.record(t.Context(), uid, []Watch{watch}, logWatch); err != nil {
		t.Fatal(err)
	}
	get("/calendar?month=2020-03", 200, &month)
	if len(month.Events) != 0 || len(month.Pending) != 1 {
		t.Fatal(month)
	}
	uid = 1
	if err := st.SetSetting("tmdb_token", ""); err != nil {
		t.Fatal(err)
	}
	get("/guide/history/1", 404, nil)
	get("/calendar?month=2020-03", 200, &month)
	if len(month.Events) != 0 || calls != 4 {
		t.Fatal(month, calls)
	}
}
