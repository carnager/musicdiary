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

type bioTransport func(*http.Request) (*http.Response, error)

func (f bioTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLocalizedBiography(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "music.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddListens(t.Context(), 1, []store.ListenInput{{Artist: "Artist", Track: "Track", ListenedAt: time.Now().Unix()}}); err != nil {
		t.Fatal(err)
	}
	const mbid = "12345678-2222-3333-4444-123456789012"
	if err := st.SaveArtistEnrichment(1, mbid, "", "", map[string]string{"bio": "Saved", "bio_url": "https://en.wikipedia.org/wiki/Artist"}); err != nil {
		t.Fatal(err)
	}
	a, err := st.Artist(t.Context(), 1, 1)
	if err != nil {
		t.Fatal(err)
	}
	e := New(st, t.TempDir())
	e.c.mb = ratelimit.New(0)
	e.c.wiki = ratelimit.New(0)
	calls := 0
	e.c.http.Transport = bioTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var data string
		switch r.URL.Host + r.URL.Path {
		case "musicbrainz.org/ws/2/artist/" + mbid:
			data = `{"relations":[{"type":"wikidata","url":{"resource":"https://www.wikidata.org/wiki/Q1"}}]}`
		case "www.wikidata.org/wiki/Special:EntityData/Q1.json":
			data = `{"entities":{"Q1":{"sitelinks":{"dewiki":{"title":"Künstler"},"enwiki":{"title":"Artist"}}}}}`
		case "de.wikipedia.org/api/rest_v1/page/summary/Künstler":
			data = `{"extract":"Deutsch","content_urls":{"desktop":{"page":"https://de.wikipedia.org/wiki/Künstler"}}}`
		case "en.wikipedia.org/api/rest_v1/page/summary/Artist":
			data = `{"extract":"English","content_urls":{"desktop":{"page":"https://en.wikipedia.org/wiki/Artist"}}}`
		default:
			t.Fatalf("unexpected request %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data)), Request: r}, nil
	})
	if b := e.Biography(t.Context(), a, "en"); b.Text != "Saved" || calls != 0 {
		t.Fatal(b, calls)
	}
	for range 2 {
		if b := e.Biography(t.Context(), a, "de"); b.Text != "Deutsch" || !strings.Contains(b.Page, "de.wikipedia.org") || calls != 3 {
			t.Fatal(b, calls)
		}
	}
	if b := e.Biography(t.Context(), a, "fr"); b.Text != "English" || calls != 6 {
		t.Fatal(b, calls)
	}
	if err := st.SetSetting("enrich_disabled", "1"); err != nil {
		t.Fatal(err)
	}
	if b := e.Biography(t.Context(), a, "it"); b.Text != "Saved" || calls != 6 {
		t.Fatal(b, calls)
	}
	if b := e.Biography(t.Context(), a, "de"); b.Text != "Deutsch" || calls != 6 {
		t.Fatal(b, calls)
	}
}
