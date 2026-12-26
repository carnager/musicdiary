package video

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func validList(name string) bool {
	return name == "watchlist" || name == "collection" || name == "ratings"
}

type change struct {
	Media
	Rating int   `json:"rating"`
	At     int64 `json:"-"`
}

func (v *Module) editLibrary(w http.ResponseWriter, r *http.Request, uid int64) {
	list := r.PathValue("list")
	if !validList(list) {
		fail(w, 404, "Unknown list")
		return
	}
	var input change
	if !decode(w, r, &input) {
		return
	}
	_, err := v.changeList(r.Context(), uid, list, []change{input}, r.Method == "DELETE")
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}

// Use one transaction for a client's entire batch. Keep the existing key
// and full metadata when the client supplies only one external ID.
func (v *Module) changeList(ctx context.Context, uid int64, list string, entries []change, remove bool) (map[string]map[string]int, error) {
	result := map[string]map[string]int{}
	for _, name := range []string{"added", "existing", "updated", "deleted"} {
		result[name] = map[string]int{"movies": 0, "episodes": 0, "shows": 0}
	}
	if len(entries) == 0 || !validList(list) {
		return nil, invalid
	}
	err := v.st.Write(ctx, func(tx *sql.Tx) error {
		c, err := v.catalog(ctx, uid, tx)
		if err != nil {
			return err
		}
		now := time.Now().Unix()
		for _, e := range entries {
			kind, key, err := e.libraryIdentity()
			if err != nil || kind == "show" && list == "collection" {
				return invalid
			}
			if list != "ratings" {
				e.Rating = 0
			} else if !remove && (e.Rating < 1 || e.Rating > 10) {
				return invalid
			}
			if e.At == 0 {
				e.At = now
			}
			if e.At < 0 || e.At > now+300 {
				return invalid
			}
			if t := c.find(e.Media); t != nil {
				e.Media = t.media.merged(e.Media)
				if old := t.lists[list]; old != nil {
					key = old.key
				} else {
					_, key, err = e.libraryIdentity()
					if err != nil {
						return err
					}
				}
			}
			if remove {
				res, err := tx.Exec("DELETE FROM video_library WHERE user_id=? AND list=? AND media_key=?", uid, list, key)
				if err != nil {
					return err
				}
				n, _ := res.RowsAffected()
				result["deleted"][kind+"s"] += int(n)
				continue
			}
			data, err := json.Marshal(e.Media)
			if err != nil {
				return err
			}
			res, err := tx.Exec(`INSERT INTO video_library(user_id,list,media_key,media,added_at,rating)
    VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,list,media_key) DO NOTHING`, uid, list, key, string(data), e.At, e.Rating)
			if err != nil {
				return err
			}
			outcome := "added"
			if n, _ := res.RowsAffected(); n == 0 {
				outcome = "existing"
				if list == "ratings" {
					res, err = tx.Exec("UPDATE video_library SET rating=?,added_at=? WHERE user_id=? AND list=? AND media_key=? AND rating<>?", e.Rating, e.At, uid, list, key, e.Rating)
					if err != nil {
						return err
					}
					if n, _ := res.RowsAffected(); n > 0 {
						outcome = "updated"
					}
				}
			}
			result[outcome][kind+"s"]++
		}
		return nil
	})
	return result, err
}

type syncEntry struct {
	Item
	Rating    int       `json:"rating"`
	Rated     time.Time `json:"rated_at"`
	Listed    time.Time `json:"listed_at"`
	Collected time.Time `json:"collected_at"`
	Watched   time.Time `json:"watched_at"`
}

type syncBatch struct {
	Movies, Episodes []syncEntry
	Shows            []struct {
		syncEntry
		Seasons []struct {
			Number   int
			Episodes []syncEntry
		}
	}
}

func (batch syncBatch) changes(list string) []change {
	var entries []change
	add := func(e syncEntry, m Media) {
		at := e.Listed
		switch list {
		case "collection":
			at = e.Collected
		case "ratings":
			at = e.Rated
		case "history":
			at = e.Watched
		}
		entry := change{Media: m, Rating: e.Rating}
		if !at.IsZero() {
			entry.At = at.Unix()
		}
		entries = append(entries, entry)
	}
	for _, e := range batch.Movies {
		add(e, Media{Movie: &e.Item})
	}
	for _, e := range batch.Episodes {
		add(e, Media{Episode: &e.Item})
	}
	for _, s := range batch.Shows {
		if len(s.Seasons) == 0 {
			add(s.syncEntry, Media{Show: &s.Item})
		}
		for _, season := range s.Seasons {
			for _, ep := range season.Episodes {
				ep.Season = season.Number
				add(ep, Media{Show: &s.Item, Episode: &ep.Item})
			}
		}
	}
	return entries
}

func (v *Module) syncLibrary(w http.ResponseWriter, r *http.Request, uid int64) {
	list := r.PathValue("list")
	if !validList(list) {
		fail(w, 404, "Unknown list")
		return
	}
	var body syncBatch
	if !decode(w, r, &body) {
		return
	}
	remove := strings.HasSuffix(r.URL.Path, "/remove")
	result, err := v.changeList(r.Context(), uid, list, body.changes(list), remove)
	if err != nil {
		problem(w, err)
		return
	}
	if remove {
		respond(w, 200, map[string]any{"deleted": result["deleted"]})
		return
	}
	delete(result, "deleted")
	respond(w, 201, result)
}

func paged(w http.ResponseWriter, r *http.Request, items []any) {
	page, limit := 1, 10
	p := r.URL.Query()
	if p.Has("page") {
		page, _ = strconv.Atoi(p.Get("page"))
	}
	if p.Has("limit") {
		limit, _ = strconv.Atoi(p.Get("limit"))
	}
	if page < 1 || page > 1000000 || limit < 1 || limit > 1000 {
		fail(w, 400, "Invalid page or limit")
		return
	}
	total := len(items)
	w.Header().Set("X-Pagination-Page", strconv.Itoa(page))
	w.Header().Set("X-Pagination-Limit", strconv.Itoa(limit))
	w.Header().Set("X-Pagination-Page-Count", strconv.Itoa((total+limit-1)/limit))
	w.Header().Set("X-Pagination-Item-Count", strconv.Itoa(total))
	first := min(total, (page-1)*limit)
	respond(w, 200, items[first:min(first+limit, total)])
}

func stamp(at int64) string { return time.Unix(at, 0).UTC().Format(time.RFC3339) }

func (v *Module) readSync(w http.ResponseWriter, r *http.Request, uid int64) {
	list := r.PathValue("list")
	if strings.HasPrefix(r.URL.Path, "/trakt/users/me/watched/") {
		list = "watched"
	}
	kind := strings.TrimSuffix(r.PathValue("kind"), "s")
	if (!validList(list) && list != "watched") || (kind != "" && kind != "movie" && kind != "episode" && kind != "show") {
		fail(w, 404, "Unknown list")
		return
	}
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	items := []any{}
	grouped := list == "watched" || list == "collection" && kind == "show"
	seen := map[*title]bool{}
	for _, row := range c.rows {
		if list == "watched" && row.source != "history" || list != "watched" && row.list != list {
			continue
		}
		t := row.title
		if grouped && kind == "show" {
			t = t.series
		}
		if t == nil || kind != "" && kind != t.kind {
			continue
		}
		if grouped && seen[t] {
			continue
		}
		seen[t] = true
		if grouped && kind == "show" {
			items = append(items, t.seriesSync(list, row.at))
			continue
		}
		entry := map[string]any{"id": row.id, "type": t.kind, t.kind: t.media.primary()}
		if t.media.Show != nil {
			entry["show"] = t.media.Show
		}
		switch list {
		case "watchlist":
			entry["listed_at"] = stamp(row.at)
		case "ratings":
			entry["rated_at"] = stamp(row.at)
			entry["rating"] = row.rating
		case "collection":
			entry["collected_at"] = stamp(row.at)
		case "watched":
			entry["last_watched_at"] = stamp(row.at)
			entry["plays"] = len(t.history)
		}
		items = append(items, entry)
	}
	paged(w, r, items)
}

func (t *title) seriesSync(list string, at int64) map[string]any {
	type season struct {
		Number   int              `json:"number"`
		Episodes []map[string]any `json:"episodes"`
	}
	var seasons []season
	plays := 0
	for _, ep := range t.episodes {
		e := ep.media.Episode
		entry := map[string]any{"number": e.Number, "ids": e.IDs}
		if list == "watched" {
			if len(ep.history) == 0 {
				continue
			}
			plays += len(ep.history)
			entry["plays"] = len(ep.history)
			entry["last_watched_at"] = stamp(ep.history[0].at)
		} else {
			col := ep.lists["collection"]
			if col == nil {
				continue
			}
			entry["collected_at"] = stamp(col.at)
		}
		if len(seasons) == 0 || seasons[len(seasons)-1].Number != e.Season {
			seasons = append(seasons, season{Number: e.Season})
		}
		s := &seasons[len(seasons)-1]
		s.Episodes = append(s.Episodes, entry)
	}
	item := map[string]any{"show": t.media.Show, "seasons": seasons}
	if list == "watched" {
		item["plays"] = plays
		item["last_watched_at"] = stamp(at)
	} else {
		item["last_collected_at"] = stamp(at)
	}
	return item
}
