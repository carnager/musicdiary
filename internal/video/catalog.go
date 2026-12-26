package video

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

// A catalogue contains only one account's records. It is an immutable view
// over history, lists and resume points, rebuilt after a committed write.
type catalogCache struct {
	mu            sync.Mutex
	user, version int64
	data          *catalog
}

type catalog struct {
	rows    []*record
	byRef   map[string]*record
	aliases map[string]*title
	titles  []*title
}

type record struct {
	id, at            int64
	source, list, key string
	progress          float64
	rating            int
	title             *title
}

func (r *record) ref() string        { return fmt.Sprintf("%s/%d", r.source, r.id) }
func (r *record) event() diary.Event { return r.title.media.event(r.id, r.at) }

type title struct {
	tracking string
	media    Media
	playback Media
	kind     string
	history  []*record
	lists    map[string]*record
	progress *record
	series   *title
	episodes []*title
}

func (m Media) libraryIdentity() (string, string, error) {
	if m.Show != nil && m.Movie == nil && m.Episode == nil {
		i := m.Show
		i.Title = strings.TrimSpace(i.Title)
		i.IDs.IMDB = strings.TrimSpace(i.IDs.IMDB)
		if i.key() == "" || len(i.Title) > 512 || len(i.IDs.IMDB) > 64 || len(i.IDs.Slug) > 512 || i.Year < 0 || i.Year > 9999 {
			return "", "", invalid
		}
		return "show", "series " + i.key(), nil
	}
	return m.identity()
}

func itemAliases(i *Item, kind string) []string {
	if i == nil {
		return nil
	}
	var keys []string
	if i.IDs.IMDB != "" {
		keys = append(keys, kind+" imdb "+i.IDs.IMDB)
	}
	for _, id := range []struct {
		name string
		n    int64
	}{{"tmdb", i.IDs.TMDB}, {"tvdb", i.IDs.TVDB}, {"trakt", i.IDs.Trakt}} {
		if id.n > 0 {
			keys = append(keys, fmt.Sprintf("%s %s %d", kind, id.name, id.n))
		}
	}
	if i.Title != "" && kind != "episode" {
		keys = append(keys, fmt.Sprintf("%s title %s %d", kind, store.Key(i.Title), i.Year))
	}
	return keys
}

func (m Media) aliases() []string {
	if m.Movie != nil {
		return itemAliases(m.Movie, "movie")
	}
	if m.Episode == nil {
		return itemAliases(m.Show, "show")
	}
	keys := itemAliases(m.Episode, "episode")
	if m.Episode.Number > 0 {
		for _, k := range itemAliases(m.Show, "show") {
			keys = append(keys, fmt.Sprintf("episode %s %d %d", k, m.Episode.Season, m.Episode.Number))
		}
	}
	return keys
}

func (m Media) primary() *Item {
	if m.Movie != nil {
		return m.Movie
	}
	if m.Episode != nil {
		return m.Episode
	}
	return m.Show
}

// A title/year match must not join different releases with conflicting IDs.
func conflict(a, b *Item) bool {
	if a == nil || b == nil {
		return false
	}
	x, y := a.IDs, b.IDs
	return (x.IMDB != "" && y.IMDB != "" && x.IMDB != y.IMDB) || (x.TMDB > 0 && y.TMDB > 0 && x.TMDB != y.TMDB) || (x.TVDB > 0 && y.TVDB > 0 && x.TVDB != y.TVDB) || (x.Trakt > 0 && y.Trakt > 0 && x.Trakt != y.Trakt)
}

func (c *catalog) find(m Media) *title {
	for _, key := range m.aliases() {
		t := c.aliases[key]
		if t != nil && !conflict(t.media.primary(), m.primary()) && !conflict(t.media.Show, m.Show) {
			return t
		}
	}
	return nil
}

func combineItem(a, b *Item) *Item {
	if a == nil {
		return b
	}
	out := *a
	if b == nil {
		return &out
	}
	out.Title = cmp.Or(a.Title, b.Title)
	out.Year = cmp.Or(a.Year, b.Year)
	if a.Number == 0 {
		out.Number, out.Season = b.Number, b.Season
	}
	out.IDs = IDs{IMDB: cmp.Or(a.IDs.IMDB, b.IDs.IMDB), TMDB: cmp.Or(a.IDs.TMDB, b.IDs.TMDB), TVDB: cmp.Or(a.IDs.TVDB, b.IDs.TVDB), Trakt: cmp.Or(a.IDs.Trakt, b.IDs.Trakt), Slug: cmp.Or(a.IDs.Slug, b.IDs.Slug)}
	return &out
}

func (m Media) merged(other Media) Media {
	return Media{
		Movie:   combineItem(m.Movie, other.Movie),
		Show:    combineItem(m.Show, other.Show),
		Episode: combineItem(m.Episode, other.Episode),
	}
}

func (c *catalog) include(m Media) *title {
	t := c.find(m)
	if t == nil {
		t = &title{kind: m.event(0, 0).Kind, media: m, lists: make(map[string]*record)}
		c.titles = append(c.titles, t)
	} else {
		t.media = t.media.merged(m)
	}
	for _, key := range m.aliases() {
		if old, ok := c.aliases[key]; ok && old != t {
			c.aliases[key] = nil
		} else {
			c.aliases[key] = t
		}
	}
	if t.kind == "episode" && m.Show != nil && m.Show.key() != "" && t.series == nil {
		t.series = c.include(Media{Show: m.Show})
		t.series.episodes = append(t.series.episodes, t)
	}
	return t
}

const historySQL = `
 SELECT 'history' AS source,id,watched_at AS at,media_key,media,'',0,0 FROM video_history WHERE user_id=?`

const catalogSQL = historySQL + `
 UNION ALL SELECT 'library',id,added_at,media_key,media,list,rating,0 FROM video_library WHERE user_id=?
 UNION ALL SELECT 'progress',id,updated_at,media_key,media,'',0,progress FROM video_progress WHERE user_id=?
 UNION ALL SELECT 'tracking',id,0,media_key,media,state,0,0 FROM video_tracking WHERE user_id=?`

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func (v *Module) catalog(ctx context.Context, uid int64, db queryer) (*catalog, error) {
	return v.cache.load(ctx, db, v.st, uid, catalogSQL, uid, uid, uid, uid)
}

func (cache *catalogCache) load(ctx context.Context, db queryer, st *store.Store, uid int64, query string, args ...any) (*catalog, error) {
	cache.mu.Lock()
	defer cache.mu.Unlock()
	ver := st.Version()
	if cache.data != nil && cache.user == uid && cache.version == ver {
		return cache.data, nil
	}
	rows, err := db.QueryContext(ctx, query+` ORDER BY at DESC,id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	c := &catalog{byRef: map[string]*record{}, aliases: map[string]*title{}}
	for rows.Next() {
		var data []byte
		var m Media
		r := new(record)
		if err := rows.Scan(&r.source, &r.id, &r.at, &r.key, &data, &r.list, &r.rating, &r.progress); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &m); err != nil {
			return nil, err
		}
		r.title = c.include(m)
		if r.source == "history" || r.source == "progress" {
			r.title.playback = r.title.playback.merged(m)
		}
		c.rows = append(c.rows, r)
		c.byRef[r.ref()] = r
		switch r.source {
		case "tracking":
			r.title.tracking = r.list
		case "history":
			r.title.history = append(r.title.history, r)
		case "library":
			if r.title.lists[r.list] == nil {
				r.title.lists[r.list] = r
			}
		case "progress":
			if r.title.progress == nil {
				r.title.progress = r
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, t := range c.titles {
		slices.SortFunc(t.episodes, func(a, b *title) int {
			x, y := a.media.Episode, b.media.Episode
			return cmp.Or(cmp.Compare(x.Season, y.Season), cmp.Compare(x.Number, y.Number))
		})
	}
	cache.user, cache.version, cache.data = uid, ver, c
	return c, nil
}

func (r *record) matches(q, kind string) bool {
	if kind != "" && kind != r.title.kind {
		return false
	}
	if q == "" {
		return true
	}
	e := r.event()
	return strings.Contains(store.Key(e.Title+" "+e.Detail), q)
}

func (v *Module) library(w http.ResponseWriter, r *http.Request, uid int64) {
	list := r.PathValue("list")
	if !validList(list) {
		fail(w, 404, "Unknown list")
		return
	}
	params := r.URL.Query()
	offset, err := strconv.Atoi(cmp.Or(params.Get("offset"), "0"))
	if err != nil || offset < 0 {
		fail(w, 400, "Invalid offset")
		return
	}
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	type entry struct {
		diary.Event
		Rating int `json:"rating,omitempty"`
		Plays  int `json:"plays"`
	}
	out := []entry{}
	query, kind := store.Key(params.Get("q")), params.Get("kind")
	for _, row := range c.rows {
		if row.list != list || !row.matches(query, kind) {
			continue
		}
		t := row.title
		plays := len(t.history)
		for _, ep := range t.episodes {
			plays += len(ep.history)
		}
		if params.Get("status") == "watched" && plays == 0 || params.Get("status") == "unwatched" && plays > 0 {
			continue
		}
		item := entry{Event: row.event(), Plays: plays}
		if rating := t.lists["ratings"]; rating != nil {
			item.Rating = rating.rating
		}
		out = append(out, item)
	}
	switch params.Get("sort") {
	case "title":
		slices.SortStableFunc(out, func(a, b entry) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) })
	case "oldest":
		slices.Reverse(out)
	case "rating":
		slices.SortStableFunc(out, func(a, b entry) int { return cmp.Compare(b.Rating, a.Rating) })
	}
	total := len(out)
	offset = min(offset, total)
	respond(w, 200, map[string]any{"events": out[offset:min(offset+50, total)], "total": total})
}

func (t *title) state() map[string]any {
	result := map[string]any{"media": t.media, "watchlist": t.lists["watchlist"] != nil, "collection": t.lists["collection"] != nil, "rating": 0}
	if rating := t.lists["ratings"]; rating != nil {
		result["rating"] = rating.rating
	}
	if t.progress != nil {
		result["progress"] = t.progress.progress
	}
	return result
}

func (v *Module) titleInfo(w http.ResponseWriter, r *http.Request, uid int64) {
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	row := c.byRef[r.PathValue("source")+"/"+r.PathValue("id")]
	if row == nil {
		problem(w, sql.ErrNoRows)
		return
	}
	t := row.title
	result := t.state()
	result["entry"] = row.event()
	result["today"] = time.Now().In(v.st.UserLocation(uid)).Format(time.DateOnly)
	result["list"] = row.list
	watches := []diary.Event{}
	for _, h := range t.history {
		watches = append(watches, h.event())
	}
	result["watches"] = watches
	series := t.series
	if t.kind == "show" {
		series = t
	}
	if series != nil {
		result["tracking"] = series.tracking
		result["series"] = series.state()
		result["series_title"] = series.media.Show.label()
		episodes := []map[string]any{}
		for _, ep := range series.episodes {
			ref := ep.representative()
			if ref == nil {
				continue
			}
			e := ep.media.Episode
			episodes = append(episodes, map[string]any{"ref": ref.ref(), "season": e.Season, "number": e.Number, "name": e.Title, "media": ep.media, "plays": len(ep.history), "current": t == ep})
		}
		result["episodes"] = episodes
	}
	respond(w, 200, result)
}

// Completing a resumable item removes its old positions, including any
// recorded using a different provider ID for the same title.
func (v *Module) finish(w http.ResponseWriter, r *http.Request, uid int64) {
	var id int64
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		c, err := v.catalog(r.Context(), uid, tx)
		if err != nil {
			return err
		}
		row := c.byRef[r.PathValue("source")+"/"+r.PathValue("id")]
		if row == nil {
			return sql.ErrNoRows
		}
		t := row.title
		if t.kind == "show" {
			return invalid
		}
		if err := c.complete(tx, uid, t, t.media, 0); err != nil {
			return err
		}
		if r.URL.Query().Get("link") == "1" {
			return tx.QueryRow("SELECT last_insert_rowid()").Scan(&id)
		}
		return nil
	})
	if err != nil {
		problem(w, err)
		return
	}
	if id != 0 {
		respond(w, 200, map[string]int64{"history_id": id})
		return
	}
	w.WriteHeader(204)
}

func (t *title) watchedAt(at int64, except *record) bool {
	for _, h := range t.history {
		if h != except && h.at == at {
			return true
		}
	}
	return false
}

func (c *catalog) complete(tx *sql.Tx, uid int64, t *title, m Media, window int64) error {
	at := time.Now().Unix()
	if t != nil && len(t.history) > 0 && t.history[0].at >= at-window {
		return duplicate
	}
	counts := map[string]int64{}
	if err := addWatch(tx, uid, Watch{Media: m, WatchedAt: time.Unix(at, 0)}, counts); err != nil {
		return err
	}
	if counts["movies"]+counts["episodes"] == 0 {
		return duplicate
	}
	if err := c.dequeue(tx, uid, t, at); err != nil {
		return err
	}
	return c.clearProgress(tx, uid, t)
}

func (c *catalog) clearProgress(tx *sql.Tx, uid int64, t *title) error {
	if t == nil || t.progress == nil {
		return nil
	}
	for _, p := range c.rows {
		if p.title == t && p.source == "progress" {
			if _, err := tx.Exec("DELETE FROM video_progress WHERE id=? AND user_id=?", p.id, uid); err != nil {
				return err
			}
		}
	}
	return nil
}

func (v *Module) editWatch(w http.ResponseWriter, r *http.Request, uid int64) {
	var body struct {
		At time.Time `json:"watched_at"`
	}
	if !decode(w, r, &body) {
		return
	}
	at := body.At.Unix()
	if at < 1 || at > time.Now().Unix()+300 {
		problem(w, invalid)
		return
	}
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		c, err := v.catalog(r.Context(), uid, tx)
		if err != nil {
			return err
		}
		row := c.byRef["history/"+r.PathValue("id")]
		if row == nil {
			return sql.ErrNoRows
		}
		if row.title.watchedAt(at, row) {
			return duplicate
		}
		_, err = tx.Exec("UPDATE video_history SET watched_at=? WHERE user_id=? AND id=?", at, uid, row.id)
		return err
	})
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}
