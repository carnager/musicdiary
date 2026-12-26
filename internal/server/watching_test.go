package server

import (
	"strings"
	"testing"
)

func TestNowWatching(t *testing.T) {
	s, st := newModuleServer(t, "video")
	token := videoDevice(t, s, false)
	play := func(action, body string) {
		t.Helper()
		diaryRequest(t, s, "POST", "/trakt/scrobble/"+action, body, token, 201)
	}
	const movie = `{"movie":{"title":"Night","ids":{"tmdb":1}},"progress":23}`
	const episode = `{"show":{"title":"Waves"},"episode":{"season":2,"number":3,"title":"The coast"},"progress":0}`
	const current = "/api/video/now-watching"
	const public = "/api/video/public/me/now-watching"
	check := func(path, expected string) {
		t.Helper()
		got := strings.TrimSpace(diaryRequest(t, s, "GET", path, "", "", 200))
		if !strings.Contains(got, expected) {
			t.Fatalf("expected %q in %s", expected, got)
		}
	}

	check(current, "null")
	play("pause", movie)
	check(current, "null")
	play("start", movie)
	check(current, `"progress":23`)
	diaryRequest(t, s, "GET", public, "", "", 404)
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"1"}`, "", 200)
	check(public, "null")
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"1","video_public_live":"1"}`, "", 200)
	data := diaryRequest(t, s, "GET", public, "", "", 200)
	if !strings.Contains(data, "Night") || strings.Contains(data, "progress") || strings.Contains(data, `"id`) {
		t.Fatal(data)
	}
	play("start", episode)
	play("pause", movie)
	check(current, "S02E03 · The coast")
	check(public, "Waves")
	play("pause", episode)
	check(current, "null")
	check(public, "null")
	play("start", episode)
	play("stop", episode)
	check(current, "null")
	check("/api/video/progress", "Waves")
	play("start", episode)
	if _, err := st.DB().Exec("UPDATE video_progress SET updated_at=unixepoch()-5500"); err != nil {
		t.Fatal(err)
	}
	check(current, "null")
	check(public, "null")
	play("start", movie)
	play("stop", `{"movie":{"ids":{"tmdb":1}},"progress":90}`)
	check(current, "null")
	check("/api/video/history", "Night")
	play("start", movie)
	diaryRequest(t, s, "POST", "/trakt/scrobble/stop", `{"movie":{"ids":{"tmdb":1}},"progress":99}`, token, 409)
	check(current, "null")
	play("start", episode)
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"0"}`, "", 200)
	diaryRequest(t, s, "GET", public, "", "", 404)
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"1"}`, "", 200)
	check(public, "null")
	check(current, "Waves")
	diaryRequest(t, s, "DELETE", "/api/video/devices/1", "", "", 204)
	check(current, "null")
	check("/api/video/progress", "Waves")
}

func TestNowWatchingAccountScope(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	token := videoDevice(t, s, false)
	if err := st.SetUserPassword(1, HashPassword("password")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("alice", HashPassword("password"), false); err != nil {
		t.Fatal(err)
	}
	diaryRequest(t, s, "POST", "/trakt/scrobble/start", `{"movie":{"title":"Night"},"progress":1}`, token, 201)
	const path = "/api/video/now-watching"
	diaryRequest(t, s, "GET", path, "", "", 401)
	alice := loginUser(t, s, "alice", "password")
	if r := authedReq(s, "GET", path+"?user=me", "", alice); r.Code != 200 || strings.TrimSpace(r.Body.String()) != "null" {
		t.Fatal(r.Body)
	}
	owner := loginUser(t, s, "me", "password")
	if r := authedReq(s, "DELETE", "/api/video/progress/1", "", owner); r.Code != 204 {
		t.Fatal(r.Body)
	}
	if r := authedReq(s, "GET", path, "", owner); r.Code != 200 || strings.TrimSpace(r.Body.String()) != "null" {
		t.Fatal(r.Body)
	}
}
