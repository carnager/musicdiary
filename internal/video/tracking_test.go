package video

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestShowProgress(t *testing.T) {
	const today = "2025-01-03"
	const yesterday = "2025-01-02"
	g := &schedule{Updated: time.Now().Unix(), details: details{Status: "Returning Series"}, Seasons: []seasonGuide{
		{Number: 0, Episodes: []scheduledEpisode{{Number: 1, Date: yesterday}}},
		{Number: 1, Episodes: []scheduledEpisode{
			{Number: 1, Date: yesterday, Runtime: 45},
			{Number: 2, Date: yesterday, Runtime: 55},
			{Number: 3, Date: today},
			{Number: 4, Date: "2025-03-04"},
			{Number: 5},
		}},
		{Number: 2, Episodes: []scheduledEpisode{{Number: 1, Date: "2025-02-01"}}},
	}}
	episode := func(n int) *title { return &title{media: Media{Episode: &Item{Number: n, Season: 1}}} }
	first, second, third := episode(1), episode(2), episode(3)
	first.progress = &record{progress: 50}
	second.history = []*record{{}, {}}
	s := &title{media: Media{Show: &Item{Title: "Series"}}, episodes: []*title{first, second, third}}
	p := s.showProgress(g, today)
	if p.State != "watching" || p.Watched != 1 || p.Aired != 3 || p.Remaining != 2 || p.Minutes != 23 || p.Unknown != 1 || p.Next.Number != 1 || p.Upcoming.Season != 2 || p.CaughtUp {
		t.Fatal(p)
	}
	if local := s.showProgress(nil, today); local.Guide || local.CaughtUp || local.Watched != 1 || local.Next != nil {
		t.Fatal(local)
	}
	undated := &schedule{Seasons: []seasonGuide{{Number: 1, Episodes: []scheduledEpisode{{Number: 2}}}}}
	if p := s.showProgress(undated, today); p.Guide || p.CaughtUp || p.Watched != 1 {
		t.Fatal(p)
	}
	first.history = []*record{{}}
	third.history = []*record{{}}
	if p := s.showProgress(g, today); !p.CaughtUp || p.Next != nil || p.State != "watching" {
		t.Fatal(p)
	}
	g.Status = "Ended"
	g.Seasons = g.Seasons[:2]
	g.Seasons[1].Episodes = g.Seasons[1].Episodes[:3]
	if p := s.showProgress(g, today); p.State != "completed" || !p.Ended {
		t.Fatal(p)
	}
	s.tracking = "paused"
	if p := s.showProgress(g, today); p.State != "paused" {
		t.Fatal(p)
	}
	s.tracking = ""
	g.Updated = 0
	if p := s.showProgress(g, today); p.CaughtUp || !p.Stale || p.State != "watching" {
		t.Fatal(p)
	}
}

func TestCalendarRefreshOptIn(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, err := New(st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateUser("other", "", false)
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	v.tmdb = mockTMDB(t, func(r *http.Request) (int, string) {
		calls++
		if r.URL.Path != "/3/movie/1" {
			t.Fatal(r.URL.Path)
		}
		return 200, `{"id":1,"title":"Film","release_date":"2025-01-02"}`
	})
	for _, uid := range []int64{1, other.ID} {
		if _, err := v.changeList(t.Context(), uid, "watchlist", []change{{Media: Media{Movie: &Item{IDs: IDs{TMDB: uid}}}}}, false); err != nil {
			t.Fatal(err)
		}
	}
	run := func(want int) {
		t.Helper()
		if err := v.refreshCalendars(t.Context()); err != nil {
			t.Fatal(err)
		}
		if calls != want {
			t.Fatalf("got %d calls, want %d", calls, want)
		}
	}
	set := func(body string) {
		w := httptest.NewRecorder()
		v.preferences(w, httptest.NewRequest("PUT", "/", strings.NewReader(body)), 1)
		if w.Code != 200 {
			t.Fatal(w.Body.String())
		}
	}
	set(`{"auto_calendar":true}`)
	run(0)
	if err := st.SetSetting("tmdb_token", "test"); err != nil {
		t.Fatal(err)
	}
	set(`{"auto_calendar":false}`)
	run(0)
	set(`{"auto_calendar":true}`)
	run(1)
	// A fresh persisted guide avoids even a disk cache lookup.
	v.tmdb = mockTMDB(t, func(r *http.Request) (int, string) { t.Fatal(r.URL.Path); return 500, "" })
	run(1)
	if guides, err := v.schedules(t.Context(), other.ID); err != nil || len(guides) != 0 {
		t.Fatal(err, guides)
	}
	if guides, err := v.schedules(t.Context(), 1); err != nil || len(guides) != 1 {
		t.Fatal(err, guides)
	}
}
