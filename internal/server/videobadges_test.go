package server

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVideoBadges(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	const base = "/u/me/video/badge/"
	now := time.Now().In(st.UserLocation(1))
	noon := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 1, 0, now.Location())
	body := fmt.Sprintf(`[
	{"movie":{"title":"Ocean & <Sea>","ids":{"tmdb":37}},"watched_at":%q},
	{"show":{"title":"Tides","ids":{"tmdb":19}},"episode":{"season":1,"number":2,"title":"Waves"},"watched_at":%q},
	{"show":{"title":"Tides","ids":{"tmdb":19}},"episode":{"season":1,"number":1},"watched_at":"2024-01-02T12:34:00Z"}]`,
		noon.Format(time.RFC3339), noon.AddDate(0, 0, -1).Format(time.RFC3339))
	diaryRequest(t, s, "POST", "/api/video/history", body, "", 201)
	diaryRequest(t, s, "PUT", "/api/video/library/watchlist", `{"movie":{"title":"Private list"}}`, "", 204)
	diaryRequest(t, s, "PUT", "/api/video/library/ratings", `{"show":{"title":"Tides","ids":{"tmdb":19,"imdb":"tt19"}},"rating":7}`, "", 204)

	kinds := []string{"now-watching", "recent", "top", "stats", "pill", "collage"}
	diaryRequest(t, s, "PUT", "/api/settings", `{"public":"1"}`, "", 200)
	for _, kind := range kinds {
		diaryRequest(t, s, "GET", base+kind+".svg", "", "", 404)
	}
	diaryRequest(t, s, "PUT", "/api/settings", `{"public":"0","video_public":"1"}`, "", 200)
	diaryRequest(t, s, "GET", "/u/me/badge/stats.svg", "", "", 404)

	get := func(path string) string {
		t.Helper()
		r := httptest.NewRecorder()
		s.ServeHTTP(r, httptest.NewRequest("GET", base+path, nil))
		if r.Code != 200 {
			t.Fatal(path, r.Code, r.Body)
		}
		got := r.Body.String()
		if strings.Contains(path, ".svg") {
			if !strings.HasPrefix(r.Header().Get("Content-Security-Policy"), "default-src 'none'") || !strings.HasSuffix(got, "</svg>") {
				t.Fatal(path, r.Header())
			}
			for _, secret := range []string{"Private", "<Sea>", "12:34", "13:34"} {
				if strings.Contains(got, secret) {
					t.Fatalf("%s leaks %q: %s", path, secret, got)
				}
			}
		} else if _, _, err := image.Decode(strings.NewReader(got)); err != nil {
			t.Fatal(path, err)
		}
		return got
	}
	for path, want := range map[string][]string{
		"now-watching.svg":           {"LAST WATCHED · TODAY", "Ocean &amp; &lt;Sea&gt;", ">Movie<", "@me"},
		"recent.svg":                 {"Recently watched", ">today<", ">yesterday<", ">2 Jan 2024<", "S01E02 · Waves"},
		"top.svg":                    {"Top series · All time", "Tides", ">2<"},
		"top.svg?type=movies":        {"Top movies", "Ocean"},
		"stats.svg":                  {"Watch time", ">—<", "Top series: Tides (2 plays)"},
		"stats.svg?period=7d":        {"Last 7 days", "(1 play)"},
		"pill.svg":                   {"last watched", "Ocean"},
		"pill.svg?mode=movies":       {"movies watched", ">1<"},
		"pill.svg?mode=episodes":     {"episodes watched", ">2<"},
		"pill.svg?mode=top-series":   {"top series", "Tides"},
		"collage.svg?titles=1":       {`height="720"`, "Tides"},
		"collage.svg?type=movies":    {"data:image/jpeg"},
		"top.svg?period=7d&limit=99": {"Tides"},
	} {
		got := get(path)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s misses %q in %s", path, w, got)
			}
		}
	}
	if strings.Contains(get("recent.svg?limit=1"), "Tides") {
		t.Error("limit ignored")
	}
	for _, kind := range kinds {
		get(kind + ".png?theme=light&width=360")
	}
	get("collage.jpg?grid=5x1")
	diaryRequest(t, s, "GET", base+"top.svg?type=albums", "", "", 400)
	diaryRequest(t, s, "GET", base+"unknown.svg", "", "", 404)
	diaryRequest(t, s, "GET", base+"recent.jpg", "", "", 404)

	// Running times come from saved guides, also when another entry of the
	// full catalogue knows the title under a different ID.
	if err := st.SetSetting("tmdb_token", "test"); err != nil {
		t.Fatal(err)
	}
	for key, guide := range map[string]string{
		"show IMDb tt19": `{"kind":"tv","updated":1,"seasons":[{"number":1,"episodes":[{"episode_number":1,"runtime":50},{"episode_number":2,"runtime":45}]}]}`,
		"movie TMDB 37":  `{"kind":"movie","runtime":100,"updated":1}`,
	} {
		if _, err := st.DB().Exec("INSERT INTO video_guides(user_id,media_key,updated_at,data) VALUES(1,?,1,?)", key, guide); err != nil {
			t.Fatal(err)
		}
	}
	if got := get("pill.svg?mode=time"); !strings.Contains(got, ">3h 15m<") {
		t.Fatal(got)
	}

	// Posters come from the local cache only.
	art := image.NewRGBA(image.Rect(0, 0, 342, 513))
	draw.Draw(art, art.Bounds(), image.NewUniform(color.RGBA{250, 0, 0, 255}), image.Point{}, draw.Src)
	var poster bytes.Buffer
	if err := jpeg.Encode(&poster, art, nil); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(s.tmpDir), "images", "tmdb")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for url, data := range map[string][]byte{
		"https://api.themoviedb.org/3/movie/37":     []byte(`{"id":37,"poster_path":"/cover.jpg","title":"Ocean"}`),
		"https://image.tmdb.org/t/p/w342/cover.jpg": poster.Bytes(),
	} {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256([]byte(url)))), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	im, err := png.Decode(strings.NewReader(get("collage.png?type=movies&grid=1x1&size=80&titles=0")))
	if err != nil || im.Bounds().Dx() != 80 || im.Bounds().Dy() != 120 {
		t.Fatal(err, im.Bounds())
	}
	if r, g, _, _ := im.At(40, 60).RGBA(); r>>8 < 200 || g>>8 > 40 {
		t.Fatal("poster missing", r>>8, g>>8)
	}

	// Players may send nothing but an ID. It stays off the badge.
	diaryRequest(t, s, "POST", "/api/video/history", `[{"episode":{"ids":{"imdb":"tt555"}},"watched_at":"2025-02-03T10:00:00Z"}]`, "", 201)
	if got := get("recent.svg"); !strings.Contains(got, ">Unknown episode<") || !strings.Contains(got, ">Episode<") || strings.Contains(got, "tt555") {
		t.Fatal(got)
	}

	// Live playback has its own opt-in.
	token := videoDevice(t, s, false)
	diaryRequest(t, s, "POST", "/trakt/scrobble/start", `{"movie":{"title":"Live film"},"progress":30}`, token, 201)
	for _, path := range []string{"now-watching.svg?a=1", "recent.svg?a=1", "pill.svg?a=1"} {
		if strings.Contains(get(path), "Live film") {
			t.Fatal("live title shown without consent")
		}
	}
	diaryRequest(t, s, "PUT", "/api/settings", `{"video_public":"1","video_public_live":"1"}`, "", 200)
	for path, want := range map[string]string{"now-watching.svg": "NOW WATCHING", "recent.svg": ">now<", "pill.svg": "now watching"} {
		if got := get(path); !strings.Contains(got, want) || !strings.Contains(got, "Live film") {
			t.Fatal(got)
		}
	}
}
