package server

import (
	"bytes"
	"context"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestPublicBadgesAndReportAPI(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	u, err := st.DefaultUser()
	if err != nil {
		t.Fatal(err)
	}

	now := time.Now().Unix()
	ins := []store.ListenInput{
		{Artist: `Radiohead <script>`, Track: `Reckoner & "More"`, Album: "In Rainbows", ListenedAt: now - 300},
		{Artist: "Radiohead <script>", Track: "Nude", Album: "In Rainbows", ListenedAt: now - 600},
		{Artist: "Annie Taylor", Track: "Alligator", Album: "Out Of Scale", ListenedAt: now - 900},
	}
	if _, err := st.AddListens(ctx, u.ID, ins); err != nil {
		t.Fatal(err)
	}

	// Report API works for week/month/year and rejects invalid periods.
	repRes := getJSON(t, srv, "/api/stats/report?period=week", 200)
	ov := repRes["overview"].(map[string]any)
	cur := ov["current"].(map[string]any)
	if int(cur["listens"].(float64)) != 3 {
		t.Fatalf("report listens = %v, want 3", cur["listens"])
	}
	getJSON(t, srv, "/api/stats/report?period=all", 400)

	// Private profile: every badge endpoint must return 404 (even in passwordless mode).
	for _, path := range []string{
		"/u/" + u.Username + "/badge/now-playing.svg",
		"/u/" + u.Username + "/badge/now-playing.png",
		"/u/" + u.Username + "/badge/recent.svg",
		"/u/" + u.Username + "/badge/top.png",
		"/u/" + u.Username + "/badge/stats.svg",
		"/u/" + u.Username + "/badge/pill.svg",
		"/u/" + u.Username + "/badge/collage.png",
		"/u/nonexistent/badge/now-playing.svg",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 404 {
			t.Fatalf("GET %s while private -> %d, want 404", path, rec.Code)
		}
	}

	// Enable public profile.
	if err := st.SetUserPublic(u.ID, true); err != nil {
		t.Fatal(err)
	}

	// Set live now-playing.
	if err := st.SetNowPlaying(ctx, u.ID, store.ListenInput{Artist: "Annie Taylor", Track: "Alligator", Album: "Out Of Scale"}); err != nil {
		t.Fatal(err)
	}

	checkSVG := func(path string, mustContain ...string) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s -> %d: %s", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "image/svg+xml") {
			t.Fatalf("GET %s Content-Type = %q", path, ct)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
			t.Fatalf("GET %s missing strict CSP: %q", path, csp)
		}
		body := rec.Body.String()
		if !strings.HasPrefix(body, "<svg ") || !strings.HasSuffix(body, "</svg>") {
			t.Fatalf("GET %s invalid svg envelope", path)
		}
		if strings.Contains(body, "<script>") {
			t.Fatalf("GET %s unescaped script tag in svg!", path)
		}
		for _, want := range mustContain {
			if !strings.Contains(body, want) {
				t.Fatalf("GET %s missing %q in SVG", path, want)
			}
		}
	}

	checkPNG := func(path string) {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != 200 {
			t.Fatalf("GET %s -> %d: %s", path, rec.Code, rec.Body.String())
		}
		if ct := rec.Header().Get("Content-Type"); ct != "image/png" {
			t.Fatalf("GET %s Content-Type = %q", path, ct)
		}
		im, err := png.Decode(bytes.NewReader(rec.Body.Bytes()))
		if err != nil || im.Bounds().Dx() <= 0 || im.Bounds().Dy() <= 0 {
			t.Fatalf("GET %s invalid PNG: err=%v", path, err)
		}
	}

	base := "/u/" + u.Username + "/badge/"
	checkSVG(base+"now-playing.svg", "NOW PLAYING", "Alligator", "Annie Taylor")
	checkPNG(base + "now-playing.png?theme=light&accent=4fd1b2&width=360")
	checkSVG(base+"recent.svg?limit=3&theme=transparent&border=0", "Recent tracks", "Alligator", "&lt;script&gt;")
	checkPNG(base + "recent.png?limit=3")
	checkSVG(base+"top.svg?type=artists&period=7d&limit=5", "Top artists", "Radiohead")
	checkPNG(base + "top.png?type=albums&period=all&limit=5")
	checkPNG(base + "top.png?type=tracks&period=30d&limit=5")
	checkSVG(base+"stats.svg?period=all", "Scrobbles", "musicdiary")
	checkPNG(base + "stats.png?period=7d&theme=light")
	checkSVG(base+"pill.svg?mode=now", "now playing", "Annie Taylor")
	checkPNG(base + "pill.png?mode=scrobbles")
	checkSVG(base+"pill.svg?mode=top-artist&period=7d", "top artist", "Radiohead")
	checkPNG(base + "pill.png?mode=top-album&period=7d")
	checkSVG(base+"collage.svg?grid=3x3&period=7d&titles=1&plays=1", "In Rainbows")
	checkPNG(base + "collage.png?grid=5x1&period=7d&titles=1")

	// JPEG collage
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest("GET", base+"collage.jpg?grid=3x3&period=7d&titles=0", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("collage.jpg -> %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if _, err := jpeg.Decode(bytes.NewReader(rec.Body.Bytes())); err != nil {
		t.Fatalf("invalid JPEG collage: %v", err)
	}

	// Unsupported extension / kind -> 404
	for _, bad := range []string{base + "now-playing.jpg", base + "unknown.svg", base + "bad"} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", bad, nil))
		if rec.Code != 404 {
			t.Fatalf("GET %s -> %d, want 404", bad, rec.Code)
		}
	}
}

func TestPlaybackBadgeAccent(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()
	u, err := st.DefaultUser()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetUserPublic(u.ID, true); err != nil {
		t.Fatal(err)
	}
	track := store.ListenInput{Artist: "Artist", Track: "Track", ListenedAt: time.Now().Unix() - 300}
	if _, err := st.AddListens(ctx, u.ID, []store.ListenInput{track}); err != nil {
		t.Fatal(err)
	}
	get := func(path string) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest("GET", "/u/"+u.Username+"/badge/"+path, nil))
		if rec.Code != 200 {
			t.Fatalf("%s returned %d", path, rec.Code)
		}
		return rec.Body.Bytes()
	}
	for _, live := range []bool{false, true} {
		status := "LAST PLAYED"
		if live {
			if err := st.SetNowPlaying(ctx, u.ID, store.ListenInput{Artist: "Artist", Track: "Live"}); err != nil {
				t.Fatal(err)
			}
			status = "NOW PLAYING"
			if !bytes.Contains(get("now-playing.svg"), []byte(`fill="#59d38f">NOW PLAYING`)) {
				t.Error("default live status should stay green")
			}
		}
		for kind, label := range map[string]string{"now-playing": status, "recent": "Recent tracks"} {
			svg := get(kind + ".svg?accent=4fd1b2")
			if !bytes.Contains(svg, []byte(`fill="#4fd1b2">`+label)) {
				t.Errorf("missing accent on %s", label)
			}
			if live && kind == "recent" && !bytes.Contains(svg, []byte(`fill="#4fd1b2">now<`)) {
				t.Error("missing accent on live timestamp")
			}
			im, err := png.Decode(bytes.NewReader(get(kind + ".png?accent=4fd1b2")))
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for y := 0; y < 40 && !found; y++ {
				for x := 0; x < im.Bounds().Dx(); x++ {
					if color.RGBAModel.Convert(im.At(x, y)) == (color.RGBA{0x4f, 0xd1, 0xb2, 0xff}) {
						found = true
						break
					}
				}
			}
			if !found {
				t.Errorf("missing PNG accent on %s (live=%v)", kind, live)
			}
		}
	}
}
