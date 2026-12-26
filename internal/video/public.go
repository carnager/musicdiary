package video

import (
	"cmp"
	"context"
	"database/sql"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/store"
)

// Sharing is independent of the music profile. A missing row is private.
func (v *Module) Public(uid int64) bool {
	var enabled bool
	return v.st.DB().QueryRow("SELECT 1 FROM video_public WHERE user_id=?", uid).Scan(&enabled) == nil && enabled
}

func (v *Module) PublicLive(uid int64) bool {
	var enabled bool
	return v.st.DB().QueryRow("SELECT 1 FROM video_public_live WHERE user_id=?", uid).Scan(&enabled) == nil && enabled
}

func (v *Module) SetPublic(uid int64, enabled, live bool) error {
	return v.st.Write(context.Background(), func(tx *sql.Tx) error {
		query := "DELETE FROM video_public WHERE user_id=?"
		if enabled {
			query = "INSERT OR IGNORE INTO video_public(user_id) VALUES(?)"
		}
		if _, err := tx.Exec(query, uid); err != nil || !enabled {
			return err
		}
		query = "DELETE FROM video_public_live WHERE user_id=?"
		if live {
			query = "INSERT OR IGNORE INTO video_public_live(user_id) VALUES(?)"
		}
		_, err := tx.Exec(query, uid)
		return err
	})
}

func (v *Module) PublicUser(name string) *store.User {
	u, err := v.st.UserByUsername(name)
	if err != nil || !v.Public(u.ID) {
		return nil
	}
	return u
}

// Build a separate catalogue so merging aliases can't add information from
// private lists, tracking or resume points to an incomplete watch record.
func (v *Module) sharedHistory(r *http.Request) (int64, *catalog, error) {
	u := v.PublicUser(r.PathValue("user"))
	if u == nil {
		return 0, nil, sql.ErrNoRows
	}
	c, err := v.sharedCache.load(r.Context(), v.st.DB(), v.st, u.ID, historySQL, u.ID)
	return u.ID, c, err
}

type publicEntry struct {
	Watch  int64  `json:"watch"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	Date   string `json:"date"`
	Plays  int    `json:"plays,omitempty"`
	Poster int64  `json:"poster,omitempty"`
}

func (v *Module) publicHistory(w http.ResponseWriter, r *http.Request) {
	uid, c, err := v.sharedHistory(r)
	if err != nil {
		problem(w, err)
		return
	}
	q := r.URL.Query()
	tab := cmp.Or(q.Get("tab"), "history")
	offset, err := strconv.Atoi(cmp.Or(q.Get("offset"), "0"))
	if err != nil || offset < 0 || (tab != "history" && tab != "movies" && tab != "shows") {
		fail(w, 400, "Invalid page")
		return
	}
	var selected *title
	if id := q.Get("watch"); id != "" {
		row := c.byRef["history/"+id]
		if row == nil {
			problem(w, sql.ErrNoRows)
			return
		}
		selected = cmp.Or(row.title.series, row.title)
	}
	const limit = 30
	term := store.Key(q.Get("q"))
	loc := v.st.UserLocation(uid)
	provider := v.provider(uid)

	entries := make([]publicEntry, 0, limit)
	seen := make(map[*title]bool)
	// Reuse one artwork URL per series even when a page has many episodes.
	posters := make(map[*title]int64)
	movies, shows, episodes, total := 0, 0, 0, 0
	for _, t := range c.titles {
		switch t.kind {
		case "movie":
			movies++
		case "show":
			shows++
		case "episode":
			episodes++
		}
	}
	for _, row := range c.rows {
		t := cmp.Or(row.title.series, row.title)
		if selected != nil && selected != t {
			continue
		}
		if tab == "history" {
			if !row.matches(term, q.Get("kind")) {
				continue
			}
		} else {
			if seen[t] || tab == "movies" && t.kind != "movie" || tab == "shows" && t.kind != "show" {
				continue
			}
			seen[t] = true
			if term != "" && !strings.Contains(store.Key(t.media.primary().label()), term) {
				continue
			}
		}
		total++
		if total <= offset || len(entries) >= limit {
			continue
		}
		event := row.event()
		entry := publicEntry{
			Watch: row.id, Kind: event.Kind, Title: event.Title, Detail: event.Detail,
			Date: time.Unix(row.at, 0).In(loc).Format(time.DateOnly),
		}
		if tab != "history" {
			entry.Kind, entry.Title, entry.Detail = t.kind, t.media.primary().label(), ""
			entry.Plays = len(t.history)
			for _, ep := range t.episodes {
				entry.Plays += len(ep.history)
			}
		}
		poster, known := posters[t]
		if !known {
			if provider.cachedPoster(r.Context(), t) != "" {
				poster = row.id
			}
			posters[t] = poster
		}
		entry.Poster = poster
		entries = append(entries, entry)
	}
	result := map[string]any{
		"entries": entries, "total": total, "limit": limit,
		"movies": movies, "shows": shows, "episodes": episodes, "watches": len(c.rows),
	}
	if selected != nil {
		result["title"] = selected.media.primary().label()
	}
	respond(w, 200, result)
}

// A viewer can request artwork only by a shared watch, never by provider
// URL or filename. Missing artwork falls back to the generated cover.
func (c tmdbClient) cachedPoster(ctx context.Context, t *title) string {
	c.cacheOnly = true
	d, err := c.resolve(ctx, "", t.media)
	if err != nil || d.Image == "" {
		return ""
	}
	return c.posterFile(d.Image)
}

func (c *tmdbClient) posterFile(image string) string {
	if image == "" {
		return ""
	}
	address := posterBase + strings.TrimPrefix(image, "/api/video/poster")
	file, _ := c.cachePath(address)
	if _, err := os.Stat(file); err != nil {
		return ""
	}
	return file
}

func (v *Module) publicPoster(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	uid, c, err := v.sharedHistory(r)
	if err != nil {
		problem(w, err)
		return
	}
	row := c.byRef["history/"+r.PathValue("id")]
	if row == nil {
		http.NotFound(w, r)
		return
	}
	file := v.provider(uid).cachedPoster(r.Context(), cmp.Or(row.title.series, row.title))
	if file == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	http.ServeFile(w, r, file)
}
