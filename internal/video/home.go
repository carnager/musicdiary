package video

import (
	"cmp"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

type card struct {
	diary.Event
	Source   string   `json:"source"`
	Progress *float64 `json:"progress,omitempty"`
	Rating   int      `json:"rating,omitempty"`
	Series   bool     `json:"series,omitempty"`
	Season   int      `json:"season,omitempty"`
	Number   int      `json:"number,omitempty"`
}

func (r *record) card() card {
	out := card{Event: r.event(), Source: r.source}
	if p := r.title.progress; p != nil {
		out.Progress = &p.progress
	}
	if rating := r.title.lists["ratings"]; rating != nil {
		out.Rating = rating.rating
	}
	return out
}

func (t *title) representative() *record {
	if len(t.history) > 0 {
		return t.history[0]
	}
	return cmp.Or(t.progress, t.lists["collection"], t.lists["watchlist"], t.lists["ratings"])
}

// Select the next known regular episode after the most recently watched
// one. A series with a resume point already has a place in Continue watching.
func (t *title) nextEpisode() *record {
	var next *record
	after := false
	for _, ep := range t.series.episodes {
		if ep.progress != nil {
			return nil
		}
		if ep == t {
			after = true
			continue
		}
		if after && next == nil && ep.media.Episode.Season > 0 && len(ep.history) == 0 {
			next = ep.representative()
		}
	}
	return next
}

// Prefer the provider's aired episode order once a guide has been loaded.
// The local-only fallback works without a token or a network connection.
func (r *record) suggestion(g *schedule, today string) *card {
	t := r.title
	if g != nil && len(g.Seasons) > 0 {
		for _, ep := range t.series.episodes {
			if ep.progress != nil {
				return nil
			}
		}
		current := t.media.Episode
		for _, s := range g.Seasons {
			if s.Number == 0 || s.Number < current.Season {
				continue
			}
			for _, ep := range s.Episodes {
				if s.Number == current.Season && ep.Number <= current.Number {
					continue
				}
				if ep.Date == "" || ep.Date > today {
					continue
				}
				if local := t.series.localEpisode(s.Number, ep.Number); local != nil && len(local.history) > 0 {
					continue
				}
				item := r.card()
				item.Title = g.label(t.series.media.Show)
				item.Rating = 0
				item.Series, item.Season, item.Number = true, s.Number, ep.Number
				item.Detail = fmt.Sprintf("S%02dE%02d", s.Number, ep.Number)
				if ep.Name != "" {
					item.Detail += " · " + ep.Name
				}
				return &item
			}
		}
		return nil
	}
	next := t.nextEpisode()
	if next == nil {
		return nil
	}
	item := next.card()
	return &item
}

func (v *Module) home(w http.ResponseWriter, r *http.Request, uid int64) {
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	guides, err := v.schedules(r.Context(), uid)
	if err != nil {
		problem(w, err)
		return
	}
	today := time.Now().In(v.st.UserLocation(uid)).Format(time.DateOnly)
	const limit = 12
	shelves := map[string][]card{"progress": {}, "next": {}, "watchlist": {}, "recent": {}, "collection": {}, "ratings": {}}
	seen := map[*title]bool{}
	for _, row := range c.rows {
		t := row.title
		var shelf string
		switch {
		case row.source == "progress" && t.progress == row && (t.series == nil || t.series.active()):
			shelf = "progress"
		case row.source == "history":
			// Keep one card per show so a long viewing session cannot fill the row.
			key := cmp.Or(t.series, t)
			if seen[key] {
				continue
			}
			seen[key] = true
			shelf = "recent"
			if t.series != nil && t.series.active() && len(shelves["next"]) < limit {
				if next := row.suggestion(guides[t.series.guideKey()], today); next != nil {
					shelves["next"] = append(shelves["next"], *next)
				}
			}
		case row.list == "watchlist" || row.list == "ratings":
			shelf = row.list
		case row.list == "collection" && t.progress == nil && len(t.history) == 0:
			shelf = "collection"
		default:
			continue
		}
		if len(shelves[shelf]) < limit {
			shelves[shelf] = append(shelves[shelf], row.card())
		}
	}
	respond(w, 200, shelves)
}

// Search the account's own library, including incomplete and past watches.
// This endpoint works without a metadata provider and never contacts one.
func (v *Module) titles(w http.ResponseWriter, r *http.Request, uid int64) {
	query := r.URL.Query()
	q := store.Key(query.Get("q"))
	offset, err := strconv.Atoi(cmp.Or(query.Get("offset"), "0"))
	kind := query.Get("kind")
	if (q == "" && kind != "show" && kind != "movie") || len(q) > 640 || err != nil || offset < 0 {
		fail(w, 400, "Invalid search or offset")
		return
	}
	c, err := v.catalog(r.Context(), uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	seen := map[*title]bool{}
	matches := []card{}
	for _, row := range c.rows {
		t := row.title
		if kind == "show" && t.series != nil {
			t = t.series
		}
		if seen[t] || kind != "" && t.kind != kind {
			continue
		}
		e := t.media.event(row.id, row.at)
		if q != "" && !strings.Contains(store.Key(e.Title+" "+e.Detail), q) {
			continue
		}
		seen[t] = true
		if len(seen) > offset && len(matches) < 50 {
			item := row.card()
			if kind == "show" {
				item = card{Event: e, Source: row.source, Series: true}
				if rating := t.lists["ratings"]; rating != nil {
					item.Rating = rating.rating
				}
			}
			matches = append(matches, item)
		}
	}
	respond(w, 200, map[string]any{"events": matches, "total": len(seen)})
}
