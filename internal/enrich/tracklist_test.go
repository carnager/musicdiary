package enrich

import (
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/ratelimit"
	"musicdiary/internal/store"
)

func TestTracklist(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "music.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	e := New(st, t.TempDir())
	e.c.mb = ratelimit.New(0)
	const release, group = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	track := func(title string) string {
		return `{"title":"` + title + `","length":1000,"artist-credit":[{"name":"A","joinphrase":" & "},{"name":"B"}],"recording":{"id":"x"}}`
	}
	calls := 0
	e.c.http.Transport = bioTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		res := &http.Response{StatusCode: 200, Request: r}
		data := ""
		switch {
		case r.URL.Path == "/ws/2/release/"+release:
			res.StatusCode = 404
		case r.URL.Path == "/ws/2/release" && r.URL.Query().Get("release-group") == group:
			data = `{"releases":[
				{"status":"Bootleg","media":[{"tracks":[` + track("It's One") + `,` + track("Two") + `]}]},
				{"status":"Official","date":"2001","media":[{"tracks":[` + track("It's One") + `,` + track("Two") + `,` + track("Bonus") + `]}]},
				{"status":"Official","date":"2000","media":[{"tracks":[` + track("It's One") + `,` + track("Two") + `]},{"format":"DVD","tracks":[` + track("Film") + `]}]},
				{"status":"Official","date":"1999","media":[{"tracks":[` + track("Other") + `]}]}]}`
		default:
			t.Fatalf("unexpected request %s", r.URL)
		}
		res.Body = io.NopCloser(strings.NewReader(data))
		return res, nil
	})
	rel := release
	album := &store.Album{MBID: &rel, Info: []byte(`{"release_group_mbid":"` + group + `"}`)}
	got, err := e.Tracklist(t.Context(), album, []store.Track{{Title: "It’s One", Artist: "A"}})
	if err != nil || len(got) != 2 || got[0].Title != "It’s One" || got[0].Artist != "A" || got[1].Artist != "A & B" || got[1].DurationMs != 1000 {
		t.Fatal(got, err)
	}
	calls = 0
	if got, err := e.Tracklist(t.Context(), &store.Album{}, nil); err != nil || got != nil {
		t.Fatal(got, err)
	}
	st.SetSetting("enrich_disabled", "1")
	if got, err := e.Tracklist(t.Context(), album, nil); err != nil || got != nil || calls != 0 {
		t.Fatal("asked MusicBrainz while switched off", got, err)
	}
}
