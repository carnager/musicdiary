// Package video records movies and episodes independently of the music catalogue.
package video

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

type Module struct {
	refresh            chan struct{}
	names              chan int64
	unnamed            map[string]time.Time
	cache, sharedCache catalogCache
	st                 *store.Store
	tmdb               *tmdbClient
}

func New(st *store.Store, cacheDir string) (*Module, error) {
	err := st.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`
 CREATE TABLE IF NOT EXISTS video_public (
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
 );
 CREATE TABLE IF NOT EXISTS video_public_live (
  user_id INTEGER PRIMARY KEY REFERENCES video_public(user_id) ON DELETE CASCADE
 );
 CREATE TABLE IF NOT EXISTS video_watching (
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  device_id INTEGER NOT NULL REFERENCES video_devices(id) ON DELETE CASCADE,
  progress_id INTEGER NOT NULL REFERENCES video_progress(id) ON DELETE CASCADE
 );
 CREATE TABLE IF NOT EXISTS video_preferences (
  user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
  auto_calendar INTEGER NOT NULL, auto_watchlist INTEGER NOT NULL
 );
 CREATE TABLE IF NOT EXISTS video_tracking (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_key TEXT NOT NULL, media TEXT NOT NULL, state TEXT NOT NULL,
  UNIQUE(user_id, media_key)
 );
 CREATE TABLE IF NOT EXISTS video_guides (
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_key TEXT NOT NULL, updated_at INTEGER NOT NULL, data TEXT NOT NULL,
  PRIMARY KEY (user_id, media_key)
 );
 CREATE TABLE IF NOT EXISTS video_history (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_key TEXT NOT NULL, kind TEXT NOT NULL, media TEXT NOT NULL,
  watched_at INTEGER NOT NULL,
  UNIQUE(user_id, media_key, watched_at)
 );
 CREATE INDEX IF NOT EXISTS video_time ON video_history(user_id,watched_at,id);
 CREATE TABLE IF NOT EXISTS video_completion_state (
  history_id INTEGER PRIMARY KEY REFERENCES video_history(id) ON DELETE CASCADE,
  last_stop INTEGER NOT NULL, restarted_at INTEGER NOT NULL DEFAULT 0
 );
 CREATE TABLE IF NOT EXISTS video_progress (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  media_key TEXT NOT NULL, media TEXT NOT NULL,
  progress REAL NOT NULL, updated_at INTEGER NOT NULL,
  UNIQUE(user_id,media_key)
 );
 CREATE TABLE IF NOT EXISTS video_library (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
  list TEXT NOT NULL, media_key TEXT NOT NULL, media TEXT NOT NULL,
  added_at INTEGER NOT NULL, rating INTEGER NOT NULL DEFAULT 0,
  UNIQUE(user_id,list,media_key)
 );
 CREATE INDEX IF NOT EXISTS video_library_time ON video_library(user_id,list,added_at,id);
 ` + deviceSchema)
		return err
	})
	return &Module{refresh: make(chan struct{}, 1), names: make(chan int64, 16), unnamed: map[string]time.Time{}, st: st, tmdb: newTMDB(cacheDir)}, err
}

type IDs struct {
	Trakt int64  `json:"trakt,omitempty"`
	IMDB  string `json:"imdb,omitempty"`
	TMDB  int64  `json:"tmdb,omitempty"`
	TVDB  int64  `json:"tvdb,omitempty"`
	Slug  string `json:"slug,omitempty"`
}

type Item struct {
	Title  string `json:"title,omitempty"`
	Year   int    `json:"year,omitempty"`
	IDs    IDs    `json:"ids"`
	Season int    `json:"season,omitempty"`
	Number int    `json:"number,omitempty"`
}

type Media struct {
	Movie   *Item `json:"movie,omitempty"`
	Episode *Item `json:"episode,omitempty"`
	Show    *Item `json:"show,omitempty"`
}

type Watch struct {
	Media
	ID        int64     `json:"id,omitempty"`
	Type      string    `json:"type,omitempty"`
	WatchedAt time.Time `json:"watched_at,omitzero"`
}

func (i Item) externalID() string {
	switch {
	case i.IDs.IMDB != "":
		return "IMDb " + i.IDs.IMDB
	case i.IDs.TMDB > 0:
		return fmt.Sprintf("TMDB %d", i.IDs.TMDB)
	case i.IDs.TVDB > 0:
		return fmt.Sprintf("TVDB %d", i.IDs.TVDB)
	case i.IDs.Trakt > 0:
		return fmt.Sprintf("Trakt %d", i.IDs.Trakt)
	}
	return ""
}

func (i Item) key() string {
	if id := i.externalID(); id != "" {
		return id
	}
	if i.Title == "" {
		return ""
	}
	return fmt.Sprintf("title %s %d", store.Key(i.Title), i.Year)
}

func (i Item) label() string {
	if i.Title == "" {
		return i.externalID()
	}
	if i.Year > 0 {
		return fmt.Sprintf("%s (%d)", i.Title, i.Year)
	}
	return i.Title
}

var invalid = errors.New("invalid movie or episode")

func (m Media) identity() (kind, key string, err error) {
	for _, i := range []*Item{m.Movie, m.Episode, m.Show} {
		if i == nil {
			continue
		}
		i.Title = strings.TrimSpace(i.Title)
		i.IDs.IMDB = strings.TrimSpace(i.IDs.IMDB)
		if len(i.Title) > 512 || len(i.IDs.IMDB) > 64 || len(i.IDs.Slug) > 512 || i.Year < 0 || i.Year > 9999 || i.Season < 0 || i.Number < 0 {
			return "", "", invalid
		}
	}
	return m.watchKey()
}

// watchKey is also used on validated, immutable catalogue entries.
func (m Media) watchKey() (kind, key string, err error) {
	if m.Movie != nil {
		if m.Episode != nil || m.Show != nil || m.Movie.key() == "" {
			return "", "", invalid
		}
		return "movie", "movie " + m.Movie.key(), nil
	}
	if e := m.Episode; e != nil {
		if id := e.externalID(); id != "" {
			return "episode", "episode " + id, nil
		}
		if m.Show != nil && m.Show.key() != "" && e.Number > 0 {
			return "episode", fmt.Sprintf("show %s %d %d", m.Show.key(), e.Season, e.Number), nil
		}
	}
	return "", "", invalid
}

func (m Media) event(id, at int64) diary.Event {
	e := diary.Event{Module: "video", ID: id, At: at}
	if m.Movie == nil && m.Episode == nil && m.Show != nil {
		e.Kind, e.Title = "show", m.Show.label()
	} else if m.Movie != nil {
		e.Kind, e.Title = "movie", m.Movie.label()
	} else {
		e.Kind, e.Title = "episode", m.Episode.label()
		if m.Show != nil && m.Show.label() != "" {
			e.Title, e.Detail = m.Show.label(), m.Episode.Title
		}
		if m.Episode.Number > 0 {
			n := fmt.Sprintf("S%02dE%02d", m.Episode.Season, m.Episode.Number)
			if e.Detail != "" {
				n += " · " + e.Detail
			}
			e.Detail = n
		}
	}
	return e
}

func (v *Module) Feed(ctx context.Context, q diary.Query) ([]diary.Event, map[string]int64, error) {
	c, err := v.catalog(ctx, q.UserID, v.st.DB())
	if err != nil {
		return nil, nil, err
	}
	totals := map[string]int64{"movie": 0, "episode": 0}
	events := []diary.Event{}
	search := store.Key(q.Search)
	rows := c.rows
	if q.Ascending {
		rows = slices.Clone(rows)
		slices.Reverse(rows)
	}
	for _, r := range rows {
		if r.source != "history" || r.at < q.From || r.at >= q.To || !r.matches(search, q.Kind) {
			continue
		}
		totals[r.title.kind]++
		if len(events) >= q.Limit || q.Before > 0 && !r.follows(q) {
			continue
		}
		events = append(events, r.event())
	}
	return events, totals, nil
}

func (v *Module) HasWatches(ctx context.Context, userID int64) (found bool) {
	v.st.DB().QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM video_history WHERE user_id=?)`, userID).Scan(&found)
	return
}

// follows reports whether r comes after the page cursor in feed order.
func (r *record) follows(q diary.Query) bool {
	if r.at != q.Before {
		return q.Ascending == (r.at > q.Before)
	}
	// Without an ID the cursor belongs to another module and covers the
	// whole second.
	if q.BeforeID == 0 {
		return false
	}
	return q.Ascending == (r.id > q.BeforeID) && r.id != q.BeforeID
}

func (v *Module) history(ctx context.Context, q diary.Query, kind string, offset int) ([]Watch, error) {
	clause := "user_id=? AND watched_at>=? AND watched_at<?"
	args := []any{q.UserID, q.From, q.To}
	if kind != "" {
		clause += " AND kind=?"
		args = append(args, kind)
	}
	if q.Before > 0 {
		clause += " AND (watched_at,id)<(?,?)"
		args = append(args, q.Before, q.BeforeID)
	}
	rows, err := v.st.DB().QueryContext(ctx, `SELECT id,watched_at,kind,media FROM video_history WHERE `+clause+` ORDER BY watched_at DESC,id DESC LIMIT ? OFFSET ?`, append(args, q.Limit, offset)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	history := []Watch{}
	for rows.Next() {
		w, err := scanWatch(rows)
		if err != nil {
			return nil, err
		}
		history = append(history, w)
	}
	return history, rows.Err()
}

var duplicate = errors.New("already scrobbled")

const completionPercent = 80

// Players may send a stop on every progress update through the credits.
// Keep the most recent report separate from the actual watch timestamp.
// Keying by history row covers all the title's aliases and all paired devices.
func (t *title) completionRetry(tx *sql.Tx, action string, progress float64, now int64) (bool, error) {
	if t == nil || len(t.history) == 0 || action == "pause" || (action == "start" && progress >= completionPercent) {
		return false, nil
	}
	watch := t.history[0]
	var last, restart int64
	err := tx.QueryRow("SELECT last_stop,restarted_at FROM video_completion_state WHERE history_id=?", watch.id).Scan(&last, &restart)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	last = max(last, watch.at)
	if now-last > int64(10*time.Minute/time.Second) {
		return false, nil
	}
	if action == "start" {
		// Remember the first start below the completion threshold, even if
		// later heartbeats report a position near the end of the title.
		if restart == 0 {
			_, err = tx.Exec(`INSERT INTO video_completion_state(history_id,last_stop,restarted_at) VALUES(?,?,?)
 ON CONFLICT(history_id) DO UPDATE SET restarted_at=excluded.restarted_at`, watch.id, last, now)
			return false, err
		}
		return false, nil
	}
	if restart != 0 && now-restart > 30 {
		return false, nil
	}
	_, err = tx.Exec(`INSERT INTO video_completion_state(history_id,last_stop) VALUES(?,?)
 ON CONFLICT(history_id) DO UPDATE SET last_stop=excluded.last_stop,restarted_at=0`, watch.id, now)
	return true, err
}

// A scrobble updates one resume point per title. Completion and removal of
// the resume point commit together. Imports never change live playback.
func (v *Module) scrobble(ctx context.Context, uid, deviceID int64, m Media, progress float64, action string) error {
	if _, _, err := m.identity(); err != nil {
		return err
	}
	var repeated bool
	err := v.st.Write(ctx, func(tx *sql.Tx) error {
		c, err := v.catalog(ctx, uid, tx)
		if err != nil {
			return err
		}
		t := c.find(m)
		if t != nil {
			// A playback token may use previous playback metadata, but never
			// derive details from titles that only appear on private lists.
			m = t.playback.merged(m)
		}
		repeated, err = t.completionRetry(tx, action, progress, time.Now().Unix())
		if err != nil {
			return err
		}
		if repeated {
			// Commit the retry timestamp and end live playback before returning 409.
			return c.clearProgress(tx, uid, t)
		}
		if action == "scrobble" {
			return c.complete(tx, uid, t, m, time.Time{})
		}
		_, key, err := m.watchKey()
		if err != nil {
			return err
		}
		data, err := json.Marshal(m)
		if err != nil {
			return err
		}
		if t != nil && t.progress != nil && t.progress.key != key {
			if err := c.clearProgress(tx, uid, t); err != nil {
				return err
			}
		}
		var id int64
		err = tx.QueryRow(`INSERT INTO video_progress(user_id,media_key,media,progress,updated_at) VALUES(?,?,?,?,?)
    ON CONFLICT(user_id,media_key) DO UPDATE SET media=excluded.media,progress=excluded.progress,updated_at=excluded.updated_at
    RETURNING id`, uid, key, string(data), progress, time.Now().Unix()).Scan(&id)
		if err != nil {
			return err
		}
		if action == "start" {
			_, err = tx.Exec(`INSERT INTO video_watching(user_id,device_id,progress_id) VALUES(?,?,?)
                ON CONFLICT(user_id) DO UPDATE SET device_id=excluded.device_id,progress_id=excluded.progress_id`, uid, deviceID, id)
		} else {
			_, err = tx.Exec("DELETE FROM video_watching WHERE user_id=? AND progress_id=? AND device_id=?", uid, id, deviceID)
		}
		return err
	})
	if err == nil && repeated {
		return duplicate
	}
	return err
}

type historyAction int

const (
	logWatch historyAction = iota
	logUnwatched
	removeWatches
)

func (v *Module) record(ctx context.Context, uid int64, items []Watch, action historyAction) (map[string]int64, error) {
	counts := map[string]int64{"movies": 0, "episodes": 0}
	err := v.st.Write(ctx, func(tx *sql.Tx) error {
		c, err := v.catalog(ctx, uid, tx)
		if err != nil {
			return err
		}
		for _, w := range items {
			if _, _, err := w.identity(); err != nil {
				return err
			}
			t := c.find(w.Media)
			if action == removeWatches {
				if t == nil {
					continue
				}
				for _, row := range t.history {
					res, err := tx.Exec("DELETE FROM video_history WHERE user_id=? AND id=?", uid, row.id)
					if err != nil {
						return err
					}
					n, err := res.RowsAffected()
					if err != nil {
						return err
					}
					counts[t.kind+"s"] += n
				}
				continue
			}
			if w.WatchedAt.IsZero() {
				w.WatchedAt = time.Now()
			}
			if t != nil {
				if (action == logUnwatched && len(t.history) > 0) || t.watchedAt(w.WatchedAt.Unix(), nil) {
					continue
				}
				w.Media = t.playback.merged(w.Media)
			}
			before := counts["movies"]
			if err := addWatch(tx, uid, w, counts); err != nil {
				return err
			}
			if counts["movies"] > before {
				if err := c.dequeue(tx, uid, t, w.WatchedAt.Unix()); err != nil {
					return err
				}
			}
			// A backdated entry must not discard a newer rewatch in progress.
			if t != nil && t.progress != nil && t.progress.at <= w.WatchedAt.Unix() {
				if err := c.clearProgress(tx, uid, t); err != nil {
					return err
				}
			}
		}
		// A season action can consume the progress row used to open the
		// series. Return a replacement link from the same transaction.
		if action == logUnwatched && counts["episodes"] > 0 {
			var id int64
			if err := tx.QueryRow("SELECT last_insert_rowid()").Scan(&id); err != nil {
				return err
			}
			counts["history_id"] = id
		}
		return nil
	})
	return counts, err
}

func addWatch(tx *sql.Tx, uid int64, w Watch, counts map[string]int64) error {
	kind, key, err := w.watchKey()
	at := w.WatchedAt.Unix()
	if err != nil || at < 1 || at > time.Now().Unix()+300 {
		return invalid
	}
	data, err := json.Marshal(w.Media)
	if err != nil {
		return err
	}
	res, err := tx.Exec(`INSERT INTO video_history(user_id,media_key,kind,media,watched_at) VALUES(?,?,?,?,?)
     ON CONFLICT(user_id,media_key,watched_at) DO NOTHING`, uid, key, kind, string(data), at)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	counts[kind+"s"] += n
	return nil
}

func scanWatch(rows *sql.Rows) (Watch, error) {
	var w Watch
	var at int64
	var data []byte
	if err := rows.Scan(&w.ID, &at, &w.Type, &data); err != nil {
		return w, err
	}
	if err := json.Unmarshal(data, &w.Media); err != nil {
		return w, err
	}
	w.WatchedAt = time.Unix(at, 0).UTC()
	return w, nil
}
