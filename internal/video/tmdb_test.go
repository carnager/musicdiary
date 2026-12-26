package video

import (
	"context"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/ratelimit"
	"musicdiary/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func mockTMDB(t *testing.T, fn func(*http.Request) (int, string)) *tmdbClient {
	t.Helper()
	client := newTMDB(t.TempDir())
	client.pace = ratelimit.New(0)
	client.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		status, body := fn(r)
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header), Request: r}, nil
	})
	return client
}

func TestTMDBResolveAndCache(t *testing.T) {
	calls := map[string]int{}
	c := mockTMDB(t, func(r *http.Request) (int, string) {
		address := r.URL.String()
		calls[address]++
		if strings.HasPrefix(address, apiBase) {
			if r.Header.Get("Authorization") != "Bearer test" {
				t.Fatal("missing bearer token")
			}
		} else if r.Header.Get("Authorization") != "" {
			t.Fatal("sent API token to image server")
		}
		switch address {
		case apiBase + "/movie/12":
			return 200, `{"id":12,"title":"Film","release_date":"2000-02-02","runtime":97,"genres":[{"name":"Comedy"}],"poster_path":"/film.jpg","backdrop_path":"/wide.jpg","overview":"Summary"}`
		case apiBase + "/find/tt01234?external_source=imdb_id":
			return 200, `{"movie_results":[{"id":12}]}`
		case apiBase + "/find/789?external_source=tvdb_id":
			return 200, `{"tv_episode_results":[{"id":21,"show_id":20,"season_number":1,"episode_number":3,"name":"Third"}]}`
		case apiBase + "/tv/20":
			return 200, `{"id":20,"name":"Series","first_air_date":"2021-10-10","poster_path":"/series.jpg","overview":"Series summary"}`
		case apiBase + "/tv/20/season/1/episode/3":
			return 200, `{"id":21,"name":"Third","season_number":1,"episode_number":3,"runtime":50,"overview":"Episode summary"}`
		case posterBase + "/film.jpg", "https://image.tmdb.org/t/p/w1280/wide.jpg":
			return 200, "\xff\xd8\xffmock"
		default:
			t.Fatalf("unexpected URL %q", address)
			return 500, ""
		}
	})
	ctx := t.Context()
	for _, ids := range []IDs{{TMDB: 12, IMDB: "tt01234"}, {IMDB: "tt01234"}} {
		d, err := c.resolve(ctx, "test", Media{Movie: &Item{IDs: ids}})
		if err != nil || d.ID != 12 || d.Title != "Film" || d.Year != 2000 || d.Image != "/api/video/poster/film.jpg" || d.Backdrop != "/api/video/poster/wide.jpg?wide=1" || d.Runtime != 97 || len(d.Genres) != 1 || d.Genres[0] != "Comedy" {
			t.Fatal(d, err)
		}
		if _, err := c.fetch(ctx, "/w1280/wide.jpg", "", true); err != nil {
			t.Fatal(err)
		}
		if _, err := c.fetch(ctx, "/film.jpg", "", true); err != nil {
			t.Fatal(err)
		}
	}
	d, err := c.resolve(ctx, "test", Media{Episode: &Item{IDs: IDs{TVDB: 789}}})
	if err != nil || d.Title != "Series" || d.Episode != "S01E03 · Third" || d.Kind != "tv" {
		t.Fatal(d, err)
	}
	d, err = c.resolve(ctx, "test", Media{Show: &Item{IDs: IDs{TMDB: 20}}, Episode: &Item{Season: 1, Number: 3}})
	if err != nil || d.Overview != "Episode summary" || d.Runtime != 50 || d.Episode != "S01E03 · Third" {
		t.Fatal(d, err)
	}
	if len(calls) != 7 {
		t.Fatal(calls)
	}
	for path, n := range calls {
		if n != 1 {
			t.Errorf("%s requested %d times", path, n)
		}
	}
}

func TestTMDBSearchAndErrors(t *testing.T) {
	key := strings.Repeat("a", 32)
	c := mockTMDB(t, func(r *http.Request) (int, string) {
		if r.URL.Query().Get("api_key") != key || r.Header.Get("Authorization") != "" {
			t.Fatal("wrong authentication method")
		}
		switch r.URL.Path {
		case "/3/search/tv":
			if r.URL.Query().Get("first_air_date_year") != "2001" || r.URL.Query().Get("query") != "A & B" {
				t.Fatal("missing search parameters")
			}
			return 200, `{"results":[{"id":1,"name":"A & B","first_air_date":"2001-01-02","poster_path":"//bad.example/p.jpg"},{"id":2,"name":"A & B","first_air_date":"2001-02-02"}]}`
		case "/3/movie/1":
			return 401, ""
		case "/3/movie/2":
			return 429, ""
		case "/3/movie/3":
			return 200, "not JSON"
		}
		t.Fatalf("unexpected path %s", r.URL.Path)
		return 500, ""
	})
	ctx := context.Background()
	items, err := c.search(ctx, key, "tv", "A & B", 2001)
	if err != nil || len(items) != 2 || items[0].Image != "" {
		t.Fatal(items, err)
	}
	_, err = c.resolve(ctx, key, Media{Show: &Item{Title: "A & B", Year: 2001}})
	if err != errNoMatch {
		t.Fatal("ambiguous selection", err)
	}
	for id, want := range map[int64]error{1: errAuth, 2: errUnavailable, 3: errUnavailable} {
		if _, err := c.resolve(ctx, key, Media{Movie: &Item{IDs: IDs{TMDB: id}}}); err != want {
			t.Fatal(err)
		}
	}
}

func TestTMDBEpisodeContextIsPrivate(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "history.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	v, err := New(st, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	bare := Media{Episode: &Item{IDs: IDs{TMDB: 41}}}
	withShow := Media{Episode: &Item{IDs: IDs{TMDB: 41}, Season: 1, Number: 3}, Show: &Item{IDs: IDs{TMDB: 83}}}
	if _, err := v.record(ctx, 1, []Watch{{Media: withShow}}, logWatch); err != nil {
		t.Fatal(err)
	}
	c, err := v.catalog(ctx, 1, st.DB())
	if err != nil {
		t.Fatal(err)
	}
	got := c.find(bare)
	if got == nil || got.media.Show == nil || got.media.Show.IDs.TMDB != 83 || got.media.Episode.Number != 3 {
		t.Fatal(got)
	}
	other, err := v.catalog(ctx, 2, st.DB())
	if err != nil || other.find(bare) != nil {
		t.Fatal(other, err)
	}
}
