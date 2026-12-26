package video

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"math"
	"net/http"
	"time"
)

func validState(s string) bool {
	return s == "watching" || s == "paused" || s == "completed" || s == "dropped"
}

func (t *title) active() bool { return t.tracking == "" || t.tracking == "watching" }

func insertTracking(tx *sql.Tx, uid int64, m Media, state string) (bool, error) {
	kind, key, err := m.libraryIdentity()
	if err != nil || kind != "show" || !validState(state) {
		return false, invalid
	}
	data, err := json.Marshal(m)
	if err != nil {
		return false, err
	}
	result, err := tx.Exec(`INSERT INTO video_tracking(user_id,media_key,media,state)
 VALUES(?,?,?,?) ON CONFLICT(user_id,media_key) DO NOTHING`, uid, key, string(data), state)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

func (v *Module) setTracking(w http.ResponseWriter, r *http.Request, uid int64) {
	var body struct {
		State string `json:"state"`
	}
	if !decode(w, r, &body) {
		return
	}
	if !validState(body.State) && body.State != "auto" {
		fail(w, 400, "Unknown show status")
		return
	}
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		c, err := v.catalog(r.Context(), uid, tx)
		if err != nil {
			return err
		}
		row := c.byRef[r.PathValue("source")+"/"+r.PathValue("id")]
		if row == nil {
			return sql.ErrNoRows
		}
		t := cmp.Or(row.title.series, row.title)
		if t.kind != "show" {
			return invalid
		}
		// Keep the original tracking reference valid even if a later watch
		// brings in a higher-priority provider ID.
		found := false
		for _, rec := range c.rows {
			if rec.source != "tracking" || rec.title != t {
				continue
			}
			found = true
			if body.State == "auto" {
				_, err = tx.Exec("DELETE FROM video_tracking WHERE user_id=? AND id=?", uid, rec.id)
			} else {
				_, err = tx.Exec("UPDATE video_tracking SET state=? WHERE user_id=? AND id=?", body.State, uid, rec.id)
			}
			if err != nil {
				return err
			}
		}
		if !found && body.State != "auto" {
			// Validation normalizes the item in place. Keep the cached title immutable.
			show := *t.media.Show
			_, err = insertTracking(tx, uid, Media{Show: &show}, body.State)
		}
		return err
	})
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}

// Use one eligibility rule for the calendar, the refresh worker and the
// progress page. Only the progress page includes inactive shows.
func (c *catalog) tracked(includeInactive bool) []*record {
	seen := map[*title]bool{}
	var records []*record
	for _, row := range c.rows {
		if (row.source == "library" || row.title.kind == "movie") && row.list != "watchlist" {
			continue
		}
		t := cmp.Or(row.title.series, row.title)
		if t.kind == "episode" || seen[t] || (!includeInactive && !t.active()) {
			continue
		}
		seen[t] = true
		records = append(records, row)
	}
	return records
}

type episodeLink struct {
	Season int    `json:"season"`
	Number int    `json:"number"`
	Name   string `json:"name"`
	Date   string `json:"date"`
}

type showProgress struct {
	Ref       string       `json:"ref"`
	Title     string       `json:"title"`
	Image     string       `json:"image,omitempty"`
	State     string       `json:"state"`
	Tracking  string       `json:"tracking"`
	Status    string       `json:"status,omitempty"`
	Ended     bool         `json:"ended"`
	Guide     bool         `json:"guide"`
	Stale     bool         `json:"stale"`
	CaughtUp  bool         `json:"caught_up"`
	Watched   int          `json:"watched"`
	Aired     int          `json:"aired"`
	Remaining int          `json:"remaining"`
	Minutes   int          `json:"minutes"`
	Unknown   int          `json:"unknown"`
	Next      *episodeLink `json:"next,omitempty"`
	Upcoming  *episodeLink `json:"upcoming,omitempty"`
}

func (t *title) showProgress(g *schedule, today string) showProgress {
	p := showProgress{Title: t.media.Show.label(), Tracking: t.tracking, State: "planned"}
	for _, ep := range t.episodes {
		if len(ep.history) > 0 || ep.progress != nil {
			p.State = "watching"
		}
		if len(ep.history) > 0 && ep.media.Episode.Season > 0 {
			p.Watched++
		}
	}
	if t.tracking != "" {
		p.State = t.tracking
	}
	if g == nil {
		return p
	}
	p.Stale, p.Image, p.Status = !g.fresh(), g.Image, g.Status
	p.Ended = g.Status == "Ended" || g.Status == "Canceled" || g.Status == "Cancelled"
	localWatched := p.Watched
	p.Watched = 0
	var minutes float64
	for _, s := range g.Seasons {
		if s.Number == 0 {
			continue
		}
		for _, ep := range s.Episodes {
			if ep.Date == "" {
				continue
			}
			p.Guide = true
			if ep.Date > today {
				if p.Upcoming == nil || p.Upcoming.Date > ep.Date {
					p.Upcoming = &episodeLink{s.Number, ep.Number, ep.Name, ep.Date}
				}
				continue
			}
			p.Aired++
			local := t.localEpisode(s.Number, ep.Number)
			if local != nil && len(local.history) > 0 {
				p.Watched++
				continue
			}
			p.Remaining++
			if p.Next == nil {
				p.Next = &episodeLink{s.Number, ep.Number, ep.Name, ep.Date}
			}
			if ep.Runtime <= 0 {
				p.Unknown++
				continue
			}
			fraction := 1.0
			if local != nil && local.progress != nil {
				fraction -= local.progress.progress / 100
			}
			minutes += float64(ep.Runtime) * fraction
		}
	}
	// An undated or specials-only response cannot establish how many
	// regular episodes have aired. Still show the local watch count.
	if !p.Guide {
		p.Watched = localWatched
		return p
	}
	p.Minutes = int(math.Ceil(minutes))
	p.CaughtUp = p.Aired > 0 && p.Remaining == 0 && !p.Stale
	if p.CaughtUp && p.Ended && p.Upcoming == nil && t.tracking == "" {
		p.State = "completed"
	}
	return p
}

func (v *Module) tracking(w http.ResponseWriter, r *http.Request, uid int64) {
	ctx := r.Context()
	c, err := v.catalog(ctx, uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	guides, err := v.schedules(ctx, uid)
	if err != nil {
		problem(w, err)
		return
	}
	today := time.Now().In(v.st.UserLocation(uid)).Format(time.DateOnly)
	shows := []showProgress{}
	for _, row := range c.tracked(true) {
		t := cmp.Or(row.title.series, row.title)
		if t.kind != "show" {
			continue
		}
		p := t.showProgress(guides[t.guideKey()], today)
		p.Ref = row.ref()
		shows = append(shows, p)
	}
	respond(w, 200, shows)
}

type preferences struct {
	Calendar  bool `json:"auto_calendar"`
	Watchlist bool `json:"auto_watchlist"`
}

func (v *Module) getPreferences(ctx context.Context, uid int64) (preferences, error) {
	var p preferences
	err := v.st.DB().QueryRowContext(ctx, "SELECT auto_calendar,auto_watchlist FROM video_preferences WHERE user_id=?", uid).Scan(&p.Calendar, &p.Watchlist)
	if err == sql.ErrNoRows {
		err = nil
	}
	return p, err
}

func (v *Module) preferences(w http.ResponseWriter, r *http.Request, uid int64) {
	if r.Method == "GET" {
		p, err := v.getPreferences(r.Context(), uid)
		if err != nil {
			problem(w, err)
			return
		}
		respond(w, 200, p)
		return
	}
	var p preferences
	if !decode(w, r, &p) {
		return
	}
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO video_preferences(user_id,auto_calendar,auto_watchlist) VALUES(?,?,?)
 ON CONFLICT(user_id) DO UPDATE SET auto_calendar=excluded.auto_calendar,auto_watchlist=excluded.auto_watchlist`, uid, p.Calendar, p.Watchlist)
		return err
	})
	if err != nil {
		problem(w, err)
		return
	}
	if p.Calendar {
		select {
		case v.refresh <- struct{}{}:
		default:
		}
	}
	respond(w, 200, p)
}

// Apply the user's completion rule to new watches only, including scrobbles.
// Imports and date corrections never come through here.
func (c *catalog) dequeue(tx *sql.Tx, uid int64, t *title, at int64) error {
	if t == nil || t.kind != "movie" || t.lists["watchlist"] == nil {
		return nil
	}
	for _, row := range c.rows {
		if row.title != t || row.list != "watchlist" || row.at > at {
			continue
		}
		_, err := tx.Exec(`DELETE FROM video_library WHERE user_id=? AND id=? AND list='watchlist'
 AND EXISTS(SELECT 1 FROM video_preferences WHERE user_id=? AND auto_watchlist=1)`, uid, row.id, uid)
		if err != nil {
			return err
		}
	}
	return nil
}
