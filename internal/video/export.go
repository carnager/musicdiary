package video

import (
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"slices"
	"strconv"
	"time"

	"musicdiary/internal/store"
)

// matching selects history rows with the same filters as the history page.
// It returns nil when no filter is set.
func (v *Module) matching(r *http.Request, uid int64, c *catalog) (map[int64]bool, error) {
	q := r.URL.Query()
	period, kind, term := cmp.Or(q.Get("period"), "all"), q.Get("kind"), store.Key(q.Get("q"))
	if period == "all" && kind == "" && term == "" {
		return nil, nil
	}
	rg, err := v.st.ParseRange(uid, period, q.Get("date"), q.Get("from"), q.Get("to"))
	if err != nil {
		return nil, err
	}
	keep := map[int64]bool{}
	for _, row := range c.rows {
		if row.source == "history" && (period == "all" || row.at >= rg.From && row.at < rg.To) && row.matches(term, kind) {
			keep[row.id] = true
		}
	}
	return keep, nil
}

// Export watches as JSON, which can be imported again, or as CSV. Both accept
// the history page's filters.
func (v *Module) export(w http.ResponseWriter, r *http.Request, uid int64) {
	format := cmp.Or(r.URL.Query().Get("format"), "json")
	order := cmp.Or(r.URL.Query().Get("order"), "desc")
	if format != "json" && format != "csv" || order != "asc" && order != "desc" {
		fail(w, 400, "Expected format json or csv and order asc or desc")
		return
	}
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	keep, err := v.matching(r, uid, c)
	if err != nil {
		fail(w, 400, err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="watch-history.`+format+`"`)
	if format == "csv" {
		v.exportCSV(w, uid, c, keep, order == "asc")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := v.exportJSON(r.Context(), w, uid, keep, order); err != nil {
		log.Printf("video export: %v", err)
	}
}

// Read the stored records from a single snapshot without buffering them. The
// catalogue merges metadata across lists, which would change reimport keys.
func (v *Module) exportJSON(ctx context.Context, w io.Writer, uid int64, keep map[int64]bool, order string) error {
	rows, err := v.st.DB().QueryContext(ctx, "SELECT id,watched_at,kind,media FROM video_history WHERE user_id=? ORDER BY watched_at "+order+",id "+order, uid)
	if err != nil {
		return err
	}
	defer rows.Close()
	io.WriteString(w, "[")
	enc := json.NewEncoder(w)
	first := true
	for rows.Next() {
		watch, err := scanWatch(rows)
		if err != nil {
			return err
		}
		if keep != nil && !keep[watch.ID] {
			continue
		}
		if !first {
			io.WriteString(w, ",")
		}
		if err := enc.Encode(watch); err != nil {
			return err
		}
		first = false
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = io.WriteString(w, "]")
	return err
}

func (v *Module) exportCSV(w http.ResponseWriter, uid int64, c *catalog, keep map[int64]bool, ascending bool) {
	loc := v.st.UserLocation(uid)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	out := csv.NewWriter(w)
	defer out.Flush()
	out.Write([]string{"watched_at", "timestamp", "type", "title", "year", "season", "episode", "episode_title", "rating", "imdb", "tmdb", "tvdb", "trakt"})
	number := func(n int64) string {
		if n == 0 {
			return ""
		}
		return strconv.FormatInt(n, 10)
	}
	rows := c.rows
	if ascending {
		rows = slices.Clone(rows)
		slices.Reverse(rows)
	}
	for _, row := range rows {
		if row.source != "history" || keep != nil && !keep[row.id] {
			continue
		}
		t := row.title
		item := t.media.primary()
		// IDs belong to the movie or episode named in the row. The title
		// and year of an episode are those of its show.
		name, season, episode, episodeTitle := item, "", "", ""
		if t.kind == "episode" {
			name = cmp.Or(t.media.Show, item)
			season, episode, episodeTitle = strconv.Itoa(item.Season), number(int64(item.Number)), item.Title
		}
		var rating int
		if r := t.lists["ratings"]; r != nil {
			rating = r.rating
		}
		out.Write([]string{
			strconv.FormatInt(row.at, 10), time.Unix(row.at, 0).In(loc).Format(time.RFC3339), t.kind,
			name.Title, number(int64(name.Year)), season, episode, episodeTitle, number(int64(rating)),
			item.IDs.IMDB, number(item.IDs.TMDB), number(item.IDs.TVDB), number(item.IDs.Trakt),
		})
	}
}
