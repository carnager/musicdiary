package video

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestLookupNames(t *testing.T) {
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
	calls := map[string]int{}
	v.tmdb = mockTMDB(t, func(r *http.Request) (int, string) {
		address, _, _ := strings.Cut(r.URL.String(), "&")
		calls[address]++
		switch strings.TrimPrefix(address, apiBase) {
		case "/find/tt41?external_source=imdb_id":
			return 200, `{"tv_episode_results":[{"id":21,"show_id":20,"season_number":2,"episode_number":3,"name":"Third"}]}`
		case "/find/tt51?external_source=imdb_id":
			return 200, `{"movie_results":[{"id":12}]}`
		case "/find/tt404?external_source=imdb_id":
			return 200, `{}`
		case "/movie/12":
			return 200, `{"id":12,"title":"Film","release_date":"2000-02-02","poster_path":"/film.jpg"}`
		case "/movie/77":
			return 200, `{"id":77,"title":"Named","poster_path":"/named.jpg"}`
		case "/movie/88":
			return 200, `{"id":88,"title":"Old favourite","poster_path":"/old.jpg"}`
		case "/tv/20":
			return 200, `{"id":20,"name":"Series","first_air_date":"2021-10-10","poster_path":"/series.jpg"}`
		case "/tv/20/season/2/episode/3":
			return 200, `{"id":21,"name":"Third","season_number":2,"episode_number":3}`
		case posterBase + "/film.jpg", posterBase + "/series.jpg", posterBase + "/named.jpg", posterBase + "/old.jpg":
			return 200, "\xff\xd8\xffmock"
		}
		return 404, `{}`
	})
	ctx := t.Context()
	episode := Media{Episode: &Item{IDs: IDs{IMDB: "tt41"}}}
	watches := []Watch{
		{Media: episode, WatchedAt: time.Date(2025, 1, 2, 10, 0, 0, 0, time.UTC)},
		{Media: Media{Movie: &Item{IDs: IDs{IMDB: "tt51"}}}, WatchedAt: time.Date(2025, 1, 1, 10, 0, 0, 0, time.UTC)},
		{Media: Media{Episode: &Item{IDs: IDs{IMDB: "tt404"}}}, WatchedAt: time.Date(2024, 12, 1, 10, 0, 0, 0, time.UTC)},
		{Media: Media{Movie: &Item{Title: "Named", IDs: IDs{TMDB: 77}}}, WatchedAt: time.Date(2024, 11, 1, 10, 0, 0, 0, time.UTC)},
	}
	for _, uid := range []int64{1, other.ID} {
		if _, err := v.record(ctx, uid, watches, logWatch); err != nil {
			t.Fatal(err)
		}
	}
	if err := v.scrobble(ctx, 1, 0, episode, 30, "pause"); err != nil {
		t.Fatal(err)
	}
	stored := func(uid int64) map[string]string {
		t.Helper()
		out := map[string]string{}
		rows, err := st.DB().Query(`SELECT 'h',media_key,media FROM video_history WHERE user_id=?
			UNION ALL SELECT 'p',media_key,media FROM video_progress WHERE user_id=?`, uid, uid)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var kind, key, data string
			var m Media
			if err := rows.Scan(&kind, &key, &data); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(data), &m); err != nil {
				t.Fatal(err)
			}
			if _, k, err := m.watchKey(); err != nil || k != key {
				t.Fatalf("%s is stored as %s: %v", k, key, err)
			}
			out[kind+" "+key] = m.publicTitle()
			if m.Episode != nil && m.Show != nil && (m.Episode.Season != 2 || m.Episode.Number != 3) {
				t.Fatal(data)
			}
		}
		return out
	}
	before := stored(1)

	// Nothing is sent before TMDB is connected.
	if err := v.lookupNames(ctx, allUsers); err != nil || len(calls) != 0 {
		t.Fatal(err, calls)
	}
	if err := st.SetSetting("tmdb_token", "test"); err != nil {
		t.Fatal(err)
	}
	if err := v.lookupNames(ctx, 1); err != nil {
		t.Fatal(err)
	}
	named := stored(1)
	if len(named) != len(before) {
		t.Fatal(before, named)
	}
	count := map[string]int{}
	for key, title := range named {
		if _, ok := before[key]; !ok {
			t.Fatal("changed key", key)
		}
		count[title]++
	}
	if count["Series (2021)"] != 2 || count["Film (2000)"] != 1 || count["Unknown episode"] != 1 || count["Named"] != 1 {
		t.Fatal(named)
	}
	for _, title := range stored(other.ID) {
		if strings.HasPrefix(title, "Series") || strings.HasPrefix(title, "Film") {
			t.Fatal("another account changed", title)
		}
	}
	if calls[posterBase+"/named.jpg"] != 0 {
		t.Fatal("private accounts need no posters", calls)
	}

	// Titles TMDB does not know are not asked for again right away.
	clear(calls)
	if err := v.lookupNames(ctx, 1); err != nil || len(calls) != 0 {
		t.Fatal(err, calls)
	}

	// The next bare scrobble belongs to the same episode and keeps the name.
	if err := v.scrobble(ctx, 1, 0, episode, 60, "pause"); err != nil {
		t.Fatal(err)
	}
	if again := stored(1); len(again) != len(named) {
		t.Fatal(named, again)
	}
	for key, title := range stored(1) {
		if title != named[key] {
			t.Fatal(key, title)
		}
	}

	// Public badges draw saved posters only, so they are fetched beforehand.
	if err := v.SetPublic(1, true, false); err != nil {
		t.Fatal(err)
	}
	if err := v.lookupNames(ctx, 1); err != nil || calls[posterBase+"/named.jpg"] != 1 {
		t.Fatal(err, calls)
	}
	items, err := v.SharedRecent(ctx, v.PublicUser("me"), 10)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range items {
		got = append(got, item.Kind+"|"+item.Title+"|"+item.Detail)
		if (item.Art == "") != (item.Title == "Unknown episode") {
			t.Fatal("poster", item)
		}
	}
	if want := "episode|Series (2021)|S02E03 · Third,movie|Film (2000)|,episode|Unknown episode|,movie|Named|"; strings.Join(got, ",") != want {
		t.Fatal(got)
	}

	// A full pass covers every account and the top lists of public ones.
	old := []Watch{{Media: Media{Movie: &Item{Title: "Old favourite", IDs: IDs{TMDB: 88}}}, WatchedAt: time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)}}
	for i := range 10 {
		old = append(old, Watch{Media: Media{Movie: &Item{Title: "Named", IDs: IDs{TMDB: 77}}}, WatchedAt: time.Date(2025, 2, 1+i, 0, 0, 0, 0, time.UTC)})
	}
	if _, err := v.record(ctx, 1, old, logWatch); err != nil {
		t.Fatal(err)
	}
	if err := v.lookupNames(ctx, 1); err != nil || calls[apiBase+"/movie/88"] != 0 {
		t.Fatal(err, calls)
	}
	if err := v.lookupNames(ctx, allUsers); err != nil || calls[posterBase+"/old.jpg"] != 1 {
		t.Fatal(err, calls)
	}
	count = map[string]int{}
	for _, title := range stored(other.ID) {
		count[title]++
	}
	if count["Series (2021)"] != 1 || count["Film (2000)"] != 1 {
		t.Fatal(count)
	}
}
