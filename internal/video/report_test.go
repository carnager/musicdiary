package video

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

type reportResult struct {
	Range struct {
		Label, Bucket, Prev, Next string
	}
	Current, Previous totalTime
	PerDay            float64 `json:"per_day"`
	Streak            int     `json:"longest_streak"`
	Series, Movies    []ranking
	NewTitles         []ranking `json:"new_titles"`
	Genres            []genre
	Release           *struct {
		Average        int
		Oldest, Newest struct {
			Name string
			Year int
		}
	}
	Buckets []bucket
	Habits  *struct {
		DayPart string  `json:"day_part"`
		Share   float64 `json:"day_part_share"`
		Weekend float64 `json:"weekend_share"`
	}
	Busiest, Binge *busyDay
	Milestones     []milestone
	Months         []monthTotal
	Pending        []string
}

func TestReport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "video.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, err := New(st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	v.tmdb = mockTMDB(t, func(r *http.Request) (int, string) {
		t.Fatal("reports must not contact TMDB: ", r.URL.Path)
		return 500, ""
	})
	if err := st.SetUserTimezone(1, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	uid := int64(1)
	get := func(path string, status int, out any) {
		t.Helper()
		w := httptest.NewRecorder()
		h := v.report
		if strings.HasPrefix(path, "/stats") || strings.HasPrefix(path, "/trakt") {
			h = v.stats
		}
		h(w, httptest.NewRequest("GET", path, nil), uid)
		if w.Code != status {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if out != nil {
			if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
	}

	var empty reportResult
	get("/report?period=week", 200, &empty)
	if empty.Current.Plays != 0 || empty.Busiest != nil || empty.Habits != nil || empty.Release != nil || len(empty.Buckets) != 7 || empty.Series == nil || empty.Pending == nil {
		t.Fatalf("%+v", empty)
	}
	get("/report?period=all", 400, nil)
	get("/report?period=month&date=nope", 400, nil)

	at := func(s string) time.Time {
		d, err := time.ParseInLocation("2006-01-02 15:04", s, st.UserLocation(uid))
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	show := &Item{Title: "Tides", Year: 2019, IDs: IDs{TMDB: 19}}
	episode := func(n int, when string) Watch {
		return Watch{Media: Media{Show: show, Episode: &Item{Season: 1, Number: n}}, WatchedAt: at(when)}
	}
	ocean := Media{Movie: &Item{Title: "Ocean", Year: 1999, IDs: IDs{TMDB: 20}}}
	watches := []Watch{
		{Media: ocean, WatchedAt: at("2023-06-01 20:00")},
		episode(1, "2024-02-10 21:00"),
		// The local month starts an hour before the UTC one.
		episode(2, "2024-03-01 00:30"),
		episode(3, "2024-03-02 19:00"),
		episode(4, "2024-03-02 20:00"),
		episode(5, "2024-03-02 21:00"),
		episode(9, "2024-03-03 21:00"), // not in the guide
		{Media: ocean, WatchedAt: at("2024-03-05 08:00")},
		{Media: Media{Movie: &Item{Title: "Unlisted"}}, WatchedAt: at("2024-03-31 23:30")},
		{Media: Media{Movie: &Item{Title: "April"}}, WatchedAt: at("2024-04-01 00:10")},
	}
	if _, err := v.record(t.Context(), uid, watches, logWatch); err != nil {
		t.Fatal(err)
	}
	if _, err := v.changeList(t.Context(), uid, "ratings", []change{{Media: ocean, Rating: 9}}, false); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("tmdb_token", "test"); err != nil {
		t.Fatal(err)
	}
	for key, guide := range map[string]string{
		"show TMDB 19":  `{"id":19,"kind":"tv","title":"Tides","year":2018,"image":"/api/video/poster/t.jpg","genres":["Drama","Crime"],"updated":1,"seasons":[{"number":1,"episodes":[{"episode_number":1,"runtime":50},{"episode_number":2,"runtime":40},{"episode_number":3,"runtime":40},{"episode_number":4,"runtime":40},{"episode_number":5,"runtime":60}]}]}`,
		"movie TMDB 20": `{"id":20,"kind":"movie","title":"Ocean","year":1999,"runtime":100,"genres":["Drama"],"updated":1}`,
	} {
		if _, err := st.DB().Exec("INSERT INTO video_guides(user_id,media_key,updated_at,data) VALUES(1,?,1,?)", key, guide); err != nil {
			t.Fatal(err)
		}
	}

	var m reportResult
	get("/report?period=month&date=2024-03-15", 200, &m)
	want := totalTime{Plays: 7, Movies: 2, Episodes: 5, Series: 1, New: 1, Rewatches: 1, Days: 5, Seconds: 280 * 60, Untimed: 2}
	if m.Current != want {
		t.Fatalf("got %+v", m.Current)
	}
	if want := (totalTime{Plays: 1, Episodes: 1, Series: 1, New: 1, Days: 1, Seconds: 50 * 60}); m.Previous != want {
		t.Fatalf("got %+v", m.Previous)
	}
	if m.Range.Label != "March 2024" || m.Range.Prev != "2024-02-01" || m.Range.Next != "2024-04-01" || m.Range.Bucket != "day" || m.Streak != 3 {
		t.Fatalf("%+v", m)
	}
	if len(m.Buckets) != 31 || m.Buckets[0].Count != 1 || m.Buckets[1].Episodes != 3 || m.Buckets[30].Movies != 1 {
		t.Fatalf("%+v", m.Buckets)
	}
	if s := m.Series; len(s) != 1 || s[0].Count != 5 || s[0].Seconds != 180*60 || s[0].New || s[0].Image == "" || s[0].Kind != "show" {
		t.Fatalf("%+v", s)
	}
	// Equally often watched movies go by rating.
	if s := m.Movies; len(s) != 2 || s[0].Name != "Ocean (1999)" || s[0].Rating != 9 || s[0].New || !s[1].New {
		t.Fatalf("%+v", s)
	}
	if n := m.NewTitles; len(n) != 1 || n[0].Name != "Unlisted" {
		t.Fatalf("%+v", n)
	}
	if g := m.Genres; len(g) != 2 || g[0] != (genre{"Drama", 6, 280 * 60}) || g[1].Name != "Crime" || g[1].Plays != 5 {
		t.Fatalf("%+v", g)
	}
	if r := m.Release; r.Average != 2009 || r.Oldest.Year != 1999 || r.Newest.Name != "Tides (2019)" || r.Newest.Year != 2018 {
		t.Fatalf("%+v", r)
	}
	if b := m.Busiest; b.Date != "2024-03-02" || b.Plays != 3 || b.Seconds != 140*60 {
		t.Fatalf("%+v", b)
	}
	if b := m.Binge; b == nil || b.Date != "2024-03-02" || b.Plays != 3 || b.Top.Name != "Tides (2019)" {
		t.Fatalf("%+v", b)
	}
	if h := m.Habits; h.DayPart != "Evening viewer" || h.Share < .57 || h.Share > .58 || h.Weekend < .71 || h.Weekend > .72 {
		t.Fatalf("%+v", h)
	}
	if len(m.Pending) != 1 || !strings.HasPrefix(m.Pending[0], "history/") || m.Months != nil {
		t.Fatalf("%+v", m)
	}

	var y reportResult
	get("/report?period=year&date=2023-01-01", 200, &y)
	if len(y.Milestones) != 1 || y.Milestones[0].Number != 1 || y.Milestones[0].Title != "Ocean (1999)" || len(y.Months) != 12 || y.Months[5].Top.Name != "Ocean (1999)" || y.Months[4].Top != nil {
		t.Fatalf("%+v", y)
	}
	get("/report?period=year&date=2024-01-01", 200, &y)
	if y.Months[2].Plays != 7 || y.Months[2].Seconds != 280*60 || y.Months[2].Top.Name != "Tides (2019)" || y.Months[3].Plays != 1 || y.Range.Bucket != "month" || len(y.Buckets) != 12 {
		t.Fatalf("%+v", y)
	}

	var all struct {
		Seconds   int64
		Untimed   int
		Rewatches int
		Plays     int `json:"total_plays"`
		Movies    totals
		Episodes  totals
		Pending   []string
	}
	get("/stats", 200, &all)
	if all.Plays != 10 || all.Seconds != 430*60 || all.Untimed != 3 || all.Rewatches != 1 || all.Movies.Minutes != 200 || all.Movies.Plays != 4 || all.Movies.Watched != 3 || all.Episodes.Minutes != 230 || all.Movies.Ratings != 1 || len(all.Pending) != 2 {
		t.Fatalf("%+v", all)
	}
	var trakt map[string]any
	get("/trakt/users/me/stats", 200, &trakt)
	if trakt["pending"] != nil || trakt["episodes"].(map[string]any)["minutes"] != 230.0 {
		t.Fatal(trakt)
	}

	// Without a credential nothing is waiting to be looked up.
	if err := st.SetSetting("tmdb_token", ""); err != nil {
		t.Fatal(err)
	}
	get("/report?period=month&date=2024-03-15", 200, &m)
	if m.Current.Seconds != 0 || m.Current.Untimed != 7 || len(m.Pending) != 0 {
		t.Fatalf("%+v", m.Current)
	}
}

func TestMilestones(t *testing.T) {
	c := &catalog{}
	ocean := &title{kind: "movie", media: Media{Movie: &Item{Title: "Ocean"}}}
	for i := int64(1100); i > 0; i-- {
		c.rows = append(c.rows, &record{id: i, at: i, source: "history", title: ocean})
	}
	var got []int
	for _, m := range c.milestones(1, 1101) {
		if m.At != int64(m.Number) {
			t.Fatal(m)
		}
		got = append(got, m.Number)
	}
	if !slices.Equal(got, []int{1000, 500, 250, 100, 50, 1}) || len(c.milestones(101, 250)) != 0 {
		t.Fatal(got)
	}
}
