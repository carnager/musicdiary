package server

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"
)

func TestRepeatedPlayerCompletions(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	token := videoDevice(t, s, false)
	synctest.Test(t, func(t *testing.T) {
		const full = `{"show":{"title":"Burgers"},"episode":{"season":1,"number":3,"ids":{"tvdb":123,"tmdb":456}},"progress":83}`
		const retry = `{"episode":{"ids":{"tmdb":456}},"progress":95}`
		send := func(action, body string, status int) {
			t.Helper()
			diaryRequest(t, s, "POST", "/trakt/scrobble/"+action, body, token, status)
		}
		type watch struct {
			WatchedAt time.Time `json:"watched_at"`
		}
		history := func() []watch {
			t.Helper()
			var rows []watch
			got := diaryRequest(t, s, "GET", "/api/video/history", "", "", 200)
			if err := json.Unmarshal([]byte(got), &rows); err != nil {
				t.Fatal(err)
			}
			return rows
		}

		first := time.Now()
		send("stop", full, 201)
		// Reports continue through the credits, even past the initial window.
		for _, delay := range []time.Duration{45 * time.Second, 45 * time.Second, 45 * time.Second, 45 * time.Second, 8 * time.Minute} {
			time.Sleep(delay)
			send("stop", retry, 409)
		}
		if rows := history(); len(rows) != 1 || !rows[0].WatchedAt.Equal(first) {
			t.Fatalf("expected one watch at %v, got %v", first, rows)
		}
		send("start", full, 201)
		time.Sleep(time.Minute)
		send("stop", retry, 409)
		send("stop", `{"show":{"title":"Burgers"},"episode":{"season":1,"number":4},"progress":91}`, 201)
		time.Sleep(11 * time.Minute)
		send("stop", retry, 201)
		if rows := history(); len(rows) != 3 {
			t.Fatalf("missing rewatch or next episode: %v", rows)
		}

		// A genuine replay of a short title can complete inside the window.
		send("start", `{"episode":{"ids":{"tvdb":123}},"progress":2}`, 201)
		time.Sleep(2 * time.Minute)
		send("start", full, 201)
		send("stop", retry, 201)
		if rows := history(); len(rows) != 4 {
			t.Fatalf("missed explicit replay: %v", rows)
		}
		send("stop", retry, 409)
	})
}
