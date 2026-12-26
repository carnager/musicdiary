package video

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/ratelimit"
	"musicdiary/internal/store"
)

const apiBase = "https://api.themoviedb.org/3"
const posterBase = "https://image.tmdb.org/t/p/w342"

var (
	posterName     = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}\.jpg$`)
	imdbID         = regexp.MustCompile(`^tt[0-9]+$`)
	apiKey         = regexp.MustCompile(`^[a-fA-F0-9]{32}$`)
	errAuth        = errors.New("TMDB rejected the credential. Check the server settings.")
	errUnavailable = errors.New("TMDB is temporarily unavailable")
	errNoMatch     = errors.New("No matching TMDB title")
)

type tmdbClient struct {
	dir       string
	client    *http.Client
	pace      *ratelimit.Limiter
	locks     *[32]sync.Mutex
	lang      string
	cacheOnly bool
}

func newTMDB(dir string) *tmdbClient {
	return &tmdbClient{
		dir:    dir,
		locks:  new([32]sync.Mutex),
		client: &http.Client{Timeout: 12 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }},
		pace:   ratelimit.New(125 * time.Millisecond),
	}
}

// Each request gets an immutable language choice. Transport, rate limiting
// and cache locks are shared even when accounts use different languages.
func (v *Module) provider(uid int64) *tmdbClient {
	c := *v.tmdb
	c.lang = v.st.UserLanguages(uid).TMDB
	return &c
}

func (c *tmdbClient) cachePath(address string) (string, byte) {
	key := sha256.Sum256([]byte(address))
	return filepath.Join(c.dir, fmt.Sprintf("%x", key)), key[0]
}

// Cache only public provider responses. Neither user IDs, viewing times nor
// credentials are part of the cache key. Each URL has a single writer.
func (c *tmdbClient) fetch(ctx context.Context, resource, token string, image bool) ([]byte, error) {
	address := apiBase + resource
	limit := int64(2 << 20)
	ttl := 7 * 24 * time.Hour
	if strings.HasPrefix(resource, "/tv/") || strings.HasPrefix(resource, "/movie/") {
		ttl = 24 * time.Hour
	}
	if image {
		address = posterBase + resource
		if strings.HasPrefix(resource, "/w1280/") {
			address = "https://image.tmdb.org/t/p" + resource
		}
		limit = 4 << 20
		ttl = 30 * 24 * time.Hour
	}
	file, bucket := c.cachePath(address)
	// Shared profiles can use stale artwork, but must never trigger a
	// provider request or wait for an in-flight download.
	if c.cacheOnly {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, errNoMatch
		}
		return b, nil
	}
	lock := &c.locks[int(bucket)%len(c.locks)]
	lock.Lock()
	defer lock.Unlock()
	if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) < ttl {
		if b, err := os.ReadFile(file); err == nil {
			return b, nil
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, errUnavailable
	}
	if !image {
		if apiKey.MatchString(token) {
			q := req.URL.Query()
			q.Set("api_key", token)
			req.URL.RawQuery = q.Encode()
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	if err := c.pace.Wait(ctx); err != nil {
		return nil, errUnavailable
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, errUnavailable
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 401, 403:
		return nil, errAuth
	case 404:
		return nil, errNoMatch
	case 200:
	default:
		return nil, errUnavailable
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(b)) > limit {
		return nil, errUnavailable
	}
	if image {
		if http.DetectContentType(b) != "image/jpeg" {
			return nil, errUnavailable
		}
	} else if !json.Valid(b) {
		return nil, errUnavailable
	}
	if os.MkdirAll(c.dir, 0o750) == nil {
		if tmp, err := os.CreateTemp(c.dir, ".tmdb-"); err == nil {
			defer os.Remove(tmp.Name())
			_, writeErr := tmp.Write(b)
			if tmp.Close() == nil && writeErr == nil {
				os.Rename(tmp.Name(), file)
			}
		}
	}
	return b, nil
}

func (c *tmdbClient) get(ctx context.Context, resource, token string, dest any) error {
	if c.lang != "" {
		sep := "?"
		if strings.Contains(resource, "?") {
			sep = "&"
		}
		resource += sep + "language=" + url.QueryEscape(c.lang)
	}
	data, err := c.fetch(ctx, resource, token, false)
	if err != nil {
		return err
	}
	if json.Unmarshal(data, dest) != nil {
		return errUnavailable
	}
	return nil
}

type tmdbTitle struct {
	ID            int64  `json:"id"`
	Title         string `json:"title"`
	Name          string `json:"name"`
	OriginalTitle string `json:"original_title"`
	OriginalName  string `json:"original_name"`
	Date          string `json:"release_date"`
	First         string `json:"first_air_date"`
	Air           string `json:"air_date"`
	Overview      string `json:"overview"`
	Poster        string `json:"poster_path"`
	Backdrop      string `json:"backdrop_path"`
	Runtime       int    `json:"runtime"`
	Genres        []struct {
		Name string `json:"name"`
	} `json:"genres"`
	Seasons []tmdbSeason `json:"seasons"`
	Status  string       `json:"status"`
	ShowID  int64        `json:"show_id"`
	Season  int          `json:"season_number"`
	Episode int          `json:"episode_number"`
}

type tmdbSeason struct {
	Number int    `json:"season_number"`
	Name   string `json:"name"`
	Poster string `json:"poster_path"`
	Count  int    `json:"episode_count"`
}

type details struct {
	Original   string       `json:"-"`
	SeasonList []tmdbSeason `json:"-"`
	Status     string       `json:"status,omitempty"`
	Release    string       `json:"release,omitempty"`
	ID         int64        `json:"id"`
	Kind       string       `json:"kind"`
	Title      string       `json:"title"`
	Year       int          `json:"year,omitempty"`
	Image      string       `json:"image,omitempty"`
	Backdrop   string       `json:"backdrop,omitempty"`
	Overview   string       `json:"overview,omitempty"`
	Runtime    int          `json:"runtime,omitempty"`
	Genres     []string     `json:"genres,omitempty"`
	Episode    string       `json:"episode,omitempty"`
	EpisodeID  int64        `json:"-"`
	Season     int          `json:"-"`
	Number     int          `json:"-"`
	// EpisodeName is the part of Episode after the number.
	EpisodeName string `json:"-"`
	Aired       string `json:"aired,omitempty"`
}

func posterURL(path string) string {
	name := strings.TrimPrefix(path, "/")
	if posterName.MatchString(name) {
		return "/api/video/poster/" + name
	}
	return ""
}

func (t tmdbTitle) details(kind string) details {
	name, date, original := t.Title, t.Date, t.OriginalTitle
	if kind == "tv" {
		name, date, original = t.Name, t.First, t.OriginalName
	}
	year, _, _ := strings.Cut(date, "-")
	y, _ := strconv.Atoi(year)
	d := details{ID: t.ID, Kind: kind, Title: cmp.Or(name, original), Original: original, Year: y, Overview: t.Overview, Runtime: t.Runtime, SeasonList: t.Seasons, Status: t.Status, Release: date}
	d.Image = posterURL(t.Poster)
	if name := strings.TrimPrefix(t.Backdrop, "/"); posterName.MatchString(name) {
		d.Backdrop = "/api/video/poster/" + name + "?wide=1"
	}
	for _, g := range t.Genres {
		d.Genres = append(d.Genres, g.Name)
	}
	return d
}

func (c *tmdbClient) search(ctx context.Context, token, kind, title string, year int) ([]details, error) {
	q := url.Values{"query": {title}}
	if year > 0 {
		k := "year"
		if kind == "tv" {
			k = "first_air_date_year"
		}
		q.Set(k, strconv.Itoa(year))
	}
	var result struct{ Results []tmdbTitle }
	if err := c.get(ctx, "/search/"+kind+"?"+q.Encode(), token, &result); err != nil {
		return nil, err
	}
	items := []details{}
	for _, t := range result.Results {
		if t.ID > 0 {
			items = append(items, t.details(kind))
		}
		if len(items) >= 10 {
			break
		}
	}
	return items, nil
}

func (c *tmdbClient) find(ctx context.Context, token, kind string, i Item) (tmdbTitle, error) {
	var result struct {
		Movies   []tmdbTitle `json:"movie_results"`
		Shows    []tmdbTitle `json:"tv_results"`
		Episodes []tmdbTitle `json:"tv_episode_results"`
	}
	id, source := i.IDs.IMDB, "imdb_id"
	if !imdbID.MatchString(id) {
		if i.IDs.TVDB <= 0 || kind == "movie" {
			return tmdbTitle{}, errNoMatch
		}
		id, source = strconv.FormatInt(i.IDs.TVDB, 10), "tvdb_id"
	}
	if err := c.get(ctx, "/find/"+id+"?external_source="+source, token, &result); err != nil {
		return tmdbTitle{}, err
	}
	matches := result.Movies
	if kind == "tv" {
		matches = result.Shows
	}
	if kind == "episode" {
		matches = result.Episodes
	}
	if len(matches) != 1 {
		return tmdbTitle{}, errNoMatch
	}
	return matches[0], nil
}

func (c *tmdbClient) resolve(ctx context.Context, token string, m Media) (details, error) {
	kind, item := "movie", m.Movie
	if item == nil {
		kind, item = "tv", m.Show
	}
	var episode tmdbTitle
	if m.Episode != nil && (item == nil || item.key() == "") {
		match, err := c.find(ctx, token, "episode", *m.Episode)
		if err != nil {
			return details{}, err
		}
		episode = match
		item = &Item{IDs: IDs{TMDB: match.ShowID}}
	}
	if item == nil {
		return details{}, errNoMatch
	}
	id := item.IDs.TMDB
	if id <= 0 {
		match, err := c.find(ctx, token, kind, *item)
		if err != nil && !errors.Is(err, errNoMatch) {
			return details{}, err
		}
		id = match.ID
	}
	if id <= 0 && item.Title != "" {
		// A title-only entry may be in the original language or in the
		// English used before the account changed its preference.
		lookup := *c
		for {
			results, err := lookup.search(ctx, token, kind, item.Title, item.Year)
			if err != nil {
				return details{}, err
			}
			key := store.Key(item.Title)
			for _, result := range results {
				if (store.Key(result.Title) != key && store.Key(result.Original) != key) || (item.Year > 0 && item.Year != result.Year) {
					continue
				}
				if id > 0 {
					return details{}, errNoMatch
				}
				id = result.ID
			}
			if id > 0 || lookup.lang == "" {
				break
			}
			lookup.lang = ""
		}
	}
	if id <= 0 {
		return details{}, errNoMatch
	}
	var title tmdbTitle
	path := fmt.Sprintf("/%s/%d", kind, id)
	if err := c.get(ctx, path, token, &title); err != nil {
		return details{}, err
	}
	if title.ID != id {
		return details{}, errNoMatch
	}
	if c.lang != "" && (title.Overview == "" || title.Poster == "" || (title.Title == "" && title.Name == "")) {
		fallback := *c
		fallback.lang = ""
		var en tmdbTitle
		if fallback.get(ctx, path, token, &en) == nil && en.ID == id {
			title.Overview = cmp.Or(title.Overview, en.Overview)
			title.Poster = cmp.Or(title.Poster, en.Poster)
			title.Title = cmp.Or(title.Title, en.Title)
			title.Name = cmp.Or(title.Name, en.Name)
		}
	}
	info := title.details(kind)
	if e := m.Episode; e != nil {
		if episode.Episode == 0 && e.Number > 0 {
			// A missing episode still gets the series poster and overview.
			path := fmt.Sprintf("/tv/%d/season/%d/episode/%d", id, e.Season, e.Number)
			if err := c.get(ctx, path, token, &episode); err != nil {
				return info, nil
			}
			// Episode numbering can differ between providers.
			if e.IDs.TMDB > 0 && episode.ID != e.IDs.TMDB {
				return info, nil
			}
		}
		if episode.Episode > 0 {
			info.Episode = fmt.Sprintf("S%02dE%02d", episode.Season, episode.Episode)
			info.EpisodeID, info.EpisodeName, info.Season, info.Number = episode.ID, episode.Name, episode.Season, episode.Episode
			if episode.Name != "" {
				info.Episode += " · " + episode.Name
			}
			if episode.Overview != "" {
				info.Overview = episode.Overview
			}
			info.Runtime = episode.Runtime
			info.Aired = episode.Air
		}
	}
	return info, nil
}

func tmdbProblem(w http.ResponseWriter, err error) {
	switch err {
	case errNoMatch:
		fail(w, 404, err.Error())
	case errAuth:
		fail(w, 422, err.Error())
	default:
		fail(w, 503, errUnavailable.Error())
	}
}

func (v *Module) metadata(w http.ResponseWriter, r *http.Request, uid int64) {
	token := v.st.Setting("tmdb_token")
	if token == "" {
		fail(w, 404, "TMDB is disabled")
		return
	}
	// A bare episode ID from a player can use a show and coordinates
	// already known from this account's other records.
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	row := c.byRef[r.PathValue("source")+"/"+r.PathValue("id")]
	if row == nil {
		fail(w, 404, "Unknown title")
		return
	}
	media := row.title.media
	if r.URL.Query().Get("series") == "1" && row.title.series != nil {
		media = row.title.series.media
	}
	d, err := v.provider(uid).resolve(r.Context(), token, media)
	if errors.Is(err, errNoMatch) {
		respond(w, 200, nil)
		return
	}
	if err != nil {
		tmdbProblem(w, err)
		return
	}
	respond(w, 200, d)
}

func (v *Module) search(w http.ResponseWriter, r *http.Request, uid int64) {
	token := v.st.Setting("tmdb_token")
	if token == "" {
		fail(w, 404, "TMDB is disabled")
		return
	}
	q := r.URL.Query()
	kind, title := q.Get("kind"), strings.TrimSpace(q.Get("q"))
	year, err := strconv.Atoi(q.Get("year"))
	if err != nil && q.Get("year") != "" {
		fail(w, 400, "Invalid year")
		return
	}
	if (kind != "tv" && kind != "movie") || title == "" || len(title) > 512 || year < 0 || year > 9999 {
		fail(w, 400, "Choose a movie or show and enter a title")
		return
	}
	results, err := v.provider(uid).search(r.Context(), token, kind, title, year)
	if err != nil {
		tmdbProblem(w, err)
		return
	}
	respond(w, 200, results)
}

func (v *Module) poster(w http.ResponseWriter, r *http.Request, uid int64) {
	name := r.PathValue("name")
	if !posterName.MatchString(name) || v.st.Setting("tmdb_token") == "" {
		http.NotFound(w, r)
		return
	}
	path := "/" + name
	if r.URL.Query().Get("wide") == "1" {
		path = "/w1280/" + name
	}
	data, err := v.tmdb.fetch(r.Context(), path, "", true)
	if err != nil {
		tmdbProblem(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Write(data)
}
