package server

import (
	"archive/zip"
	"bytes"
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
)

func videoZIP(t *testing.T, entries ...string) string {
	t.Helper()
	var b bytes.Buffer
	writer := zip.NewWriter(&b)
	for i := 0; i < len(entries); i += 2 {
		out, err := writer.Create(entries[i])
		if err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(entries[i+1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestVideoImport(t *testing.T) {
	s, st := newModuleServer(t, "video")
	zipBody := videoZIP(t,
		"export/watched-playback.json", `[
    {"movie":{"title":"Completed"},"paused_at":"2020-01-01T10:00:00Z","progress":32},
    {"movie":{"title":"Current"},"paused_at":"2020-01-01T10:00:00Z","progress":60.3}]`,
		"watched-movies-1.json", "summary must be ignored",
		"user-settings.json", "ignored",
		"export/watched-history-2.json", `[{"movie":{"title":"Completed"},"watched_at":"2020-01-03T10:00:00Z"}]`,
		"export/watched-history-1.json", `[
    {"movie":{"title":"Completed"},"watched_at":"2020-01-02T10:00:00Z"},
    {"episode":{"season":2,"number":5,"title":"Episode"},"show":{"title":"Series"},"watched_at":"2020-01-01T11:00:00Z"}]`,
		"lists-watchlist.json", `[{"type":"show","show":{"title":"Series","ids":{"tmdb":11}},"listed_at":"2020-01-02T01:00:00Z"}]`,
		"ratings-movies.json", `[{"movie":{"title":"Completed"},"rating":8,"rated_at":"2020-01-02T01:00:00Z"}]`,
		"collection-episodes-1.json", `[{"episode":{"ids":{"tmdb":55}},"collected_at":"2020-01-02T01:00:00Z"}]`)
	post := func(body string) map[string]int {
		t.Helper()
		var counts map[string]int
		data := diaryRequest(t, s, "POST", "/api/video/import", body, "", 201)
		if err := json.Unmarshal([]byte(data), &counts); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	got := post(zipBody)
	if got["movies"] != 2 || got["episodes"] != 1 || got["skipped"] != 1 || got["progress"] != 1 || got["ratings"] != 1 || got["collection"] != 1 || got["watchlist"] != 1 {
		t.Fatal(got)
	}
	if err := st.Write(t.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec("UPDATE video_progress SET progress=77")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if repeat := post(zipBody); repeat["skipped"] != 8 {
		t.Fatal(repeat)
	}
	if p := diaryRequest(t, s, "GET", "/api/video/progress", "", "", 200); !strings.Contains(p, `"progress":77`) || strings.Contains(p, "Completed") {
		t.Fatal(p)
	}
	for list, want := range map[string]string{"ratings": `"rating":8`, "watchlist": `"kind":"show"`, "collection": `"kind":"episode"`} {
		data := diaryRequest(t, s, "GET", "/api/video/library/"+list, "", "", 200)
		if !strings.Contains(data, want) || !strings.Contains(data, `"total":1`) {
			t.Fatal(data)
		}
	}
	if got := post(`[{"movie":{"title":"New"},"watched_at":"2020-01-03T10:00:00Z"}]`); got["movies"] != 1 {
		t.Fatal(got)
	}
}

func TestVideoImportAtomic(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	first := `[{"movie":{"title":"Test"},"watched_at":"2025-02-01T00:00:00Z"}]`
	for _, body := range []string{"PKbad", videoZIP(t, "user-profile.json", "{}"),
		videoZIP(t, "watched-history-1.json", first, "watched-history-2.json", "[{}]"),
		videoZIP(t, "watched-history.json", first, "ratings-movies.json", "[]invalid"),
		videoZIP(t, "watched-history.json", first, "watched-playback.json", `[{"movie":{"title":"Test"},"progress":200,"paused_at":"2020-01-01T10:00:00Z"}]`),
		first + "[]",
	} {
		diaryRequest(t, s, "POST", "/api/video/import", body, "", 400)
		if history := diaryRequest(t, s, "GET", "/api/video/history", "", "", 200); strings.TrimSpace(history) != "[]" {
			t.Fatal(history)
		}
	}
}

func TestVideoTMDBSettingsAndIsolation(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	if err := st.SetUserPassword(1, HashPassword("adminpw")); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateUser("alice", HashPassword("alicepw"), false); err != nil {
		t.Fatal(err)
	}
	admin := loginUser(t, s, "me", "adminpw")
	alice := loginUser(t, s, "alice", "alicepw")
	credential := `{"tmdb_token":"private-credential"}`
	if r := authedReq(s, "PUT", "/api/settings", credential, alice); r.Code != 403 {
		t.Fatal(r.Code)
	}
	if r := authedReq(s, "PUT", "/api/settings", credential, admin); r.Code != 200 || strings.Contains(r.Body.String(), "private-credential") {
		t.Fatal(r.Code)
	}
	if r := authedReq(s, "GET", "/api/me", "", alice); !strings.Contains(r.Body.String(), `"tmdb_configured":true`) || strings.Contains(r.Body.String(), "private-credential") {
		t.Fatal(r.Code)
	}
	body := videoZIP(t, "watched-history.json", `[{"movie":{"title":"Private"},"watched_at":"2025-02-01T00:00:00Z"}]`,
		"lists-watchlist.json", `[{"show":{"title":"Private"},"listed_at":"2020-02-01T01:00:00Z"}]`)
	if r := authedReq(s, "POST", "/api/video/import", body, admin); r.Code != 201 {
		t.Fatal(r.Body)
	}
	tok, _ := st.CreateToken(1, "music")
	diaryRequest(t, s, "POST", "/api/video/import", body, tok, 403)
	for _, path := range []string{"/api/video/tmdb/history/1", "/api/video/tmdb/library/1", "/api/video/library/watchlist", "/api/video/poster/abc.jpg", "/api/video/search?kind=movie&q=title"} {
		diaryRequest(t, s, "GET", path, "", "", 401)
		diaryRequest(t, s, "GET", path, "", tok, 403)
	}
	for _, path := range []string{"/api/video/tmdb/history/1", "/api/video/tmdb/library/1"} {
		if r := authedReq(s, "GET", path, "", alice); r.Code != 404 {
			t.Fatal(r.Code)
		}
	}
	if r := authedReq(s, "GET", "/api/video/library/watchlist", "", alice); !strings.Contains(r.Body.String(), `"total":0`) {
		t.Fatal(r.Body)
	}
}
