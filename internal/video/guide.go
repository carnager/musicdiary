package video

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

// This is provider metadata only. Watch state is joined at read time, so
// logging an episode never requires refreshing the season from TMDB.
type schedule struct {
	details
	Language string        `json:"language,omitempty"`
	Seasons  []seasonGuide `json:"seasons,omitempty"`
	Updated  int64         `json:"updated"`
}

type seasonGuide struct {
	Number   int                `json:"number"`
	Name     string             `json:"name"`
	Image    string             `json:"image,omitempty"`
	Episodes []scheduledEpisode `json:"episodes"`
}

type scheduledEpisode struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Number  int    `json:"episode_number"`
	Date    string `json:"air_date"`
	Runtime int    `json:"runtime"`
}

func (c *tmdbClient) schedule(ctx context.Context, token string, m Media) (*schedule, error) {
	d, err := c.resolve(ctx, token, m)
	if err != nil {
		return nil, err
	}
	g := &schedule{details: d, Language: c.lang, Updated: time.Now().Unix()}
	if _, err := time.Parse(time.DateOnly, g.Release); err != nil {
		g.Release = ""
	}
	if d.Kind != "tv" {
		return g, nil
	}
	if len(d.SeasonList) > 200 {
		return nil, errUnavailable
	}
	for _, info := range d.SeasonList {
		if info.Number < 0 {
			continue
		}
		var data struct {
			Number   int                `json:"season_number"`
			Episodes []scheduledEpisode `json:"episodes"`
		}
		path := fmt.Sprintf("/tv/%d/season/%d", d.ID, info.Number)
		if err := c.get(ctx, path, token, &data); err != nil {
			if errors.Is(err, errNoMatch) && info.Count == 0 {
				continue
			}
			return nil, err
		}
		if data.Number != info.Number {
			return nil, errUnavailable
		}
		season := seasonGuide{Number: info.Number, Name: info.Name, Image: posterURL(info.Poster)}
		for _, ep := range data.Episodes {
			if ep.Number <= 0 {
				continue
			}
			if _, err := time.Parse(time.DateOnly, ep.Date); err != nil {
				ep.Date = ""
			}
			season.Episodes = append(season.Episodes, ep)
		}
		slices.SortFunc(season.Episodes, func(a, b scheduledEpisode) int { return cmp.Compare(a.Number, b.Number) })
		g.Seasons = append(g.Seasons, season)
	}
	slices.SortFunc(g.Seasons, func(a, b seasonGuide) int { return cmp.Compare(a.Number, b.Number) })
	return g, nil
}

func (t *title) guideKey() string { return t.kind + " " + t.media.primary().key() }

// Keep existing default-language guides usable on upgrade. The original
// keys always start with "show " or "movie ".
func (c *tmdbClient) guidePrefix() string {
	if c.lang == "" {
		return ""
	}
	return c.lang + "|"
}

func (g *schedule) label(item *Item) string {
	if g.Language == "" || g.Title == "" {
		return item.label()
	}
	return (Item{Title: g.Title, Year: cmp.Or(g.Year, item.Year)}).label()
}

const guideTTL = 24 * time.Hour

func (g *schedule) fresh() bool {
	return g != nil && time.Since(time.Unix(g.Updated, 0)) < guideTTL
}

// The calendar and home screen only read this account's cached schedules.
// Resolve a single local reference before doing any provider requests.
func (v *Module) guide(w http.ResponseWriter, r *http.Request, uid int64) {
	ctx := r.Context()
	token := v.st.Setting("tmdb_token")
	if token == "" {
		fail(w, 404, "TMDB is disabled")
		return
	}
	c, err := v.catalog(ctx, uid, v.st.DB())
	if err != nil {
		problem(w, err)
		return
	}
	row := c.byRef[r.PathValue("source")+"/"+r.PathValue("id")]
	if row == nil {
		problem(w, sql.ErrNoRows)
		return
	}
	t := cmp.Or(row.title.series, row.title)
	progress := r.URL.Query().Get("progress") == "1"
	if t.kind == "episode" || (progress && t.kind != "show") {
		fail(w, 404, "Unknown series")
		return
	}
	provider := v.provider(uid)
	var raw []byte
	var saved *schedule
	err = v.st.DB().QueryRowContext(ctx, "SELECT data FROM video_guides WHERE user_id=? AND media_key=?", uid, provider.guidePrefix()+t.guideKey()).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		problem(w, err)
		return
	}
	if err == nil && json.Unmarshal(raw, &saved) != nil {
		saved = nil
	}
	result := saved
	if !saved.fresh() {
		fresh, err := v.updateGuide(ctx, uid, token, provider, t)
		if err == nil {
			result = fresh
		} else if progress && saved == nil && errors.Is(err, errNoMatch) {
			respond(w, 200, nil)
			return
		} else if saved == nil || errors.Is(err, errAuth) {
			tmdbProblem(w, err)
			return
		}
	}
	// Return just the dashboard row, not every season and episode.
	if progress {
		today := time.Now().In(v.st.UserLocation(uid)).Format(time.DateOnly)
		p := t.showProgress(result, today)
		p.Ref = row.ref()
		respond(w, 200, p)
		return
	}
	if r.URL.Query().Get("sync") == "1" {
		respond(w, 200, map[string]bool{"fresh": result.fresh()})
		return
	}
	respond(w, 200, map[string]any{"guide": result, "stale": !result.fresh()})
}

func (v *Module) schedules(ctx context.Context, uid int64) (map[string]*schedule, error) {
	out := map[string]*schedule{}
	if v.st.Setting("tmdb_token") == "" {
		return out, nil
	}
	prefix := v.provider(uid).guidePrefix()
	rows, err := v.st.DB().QueryContext(ctx, `SELECT media_key,data FROM video_guides WHERE user_id=?
 AND (media_key GLOB ? OR media_key GLOB ?)`, uid, prefix+"show *", prefix+"movie *")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key string
		var raw []byte
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		var g schedule
		if json.Unmarshal(raw, &g) == nil {
			out[strings.TrimPrefix(key, prefix)] = &g
		}
	}
	return out, rows.Err()
}

type release struct {
	Date    string `json:"date"`
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	Image   string `json:"image,omitempty"`
	Season  int    `json:"season,omitempty"`
	Number  int    `json:"number,omitempty"`
	Name    string `json:"name,omitempty"`
	Watched bool   `json:"watched"`
}

func (v *Module) calendar(w http.ResponseWriter, r *http.Request, uid int64) {
	today := time.Now().In(v.st.UserLocation(uid)).Format(time.DateOnly)
	month := cmp.Or(r.URL.Query().Get("month"), today[:7])
	if _, err := time.Parse("2006-01", month); err != nil {
		fail(w, 400, "Choose a month as YYYY-MM")
		return
	}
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
	pending := []string{}
	events := []release{}
	tracked := c.tracked(false)
	for _, row := range tracked {
		t := cmp.Or(row.title.series, row.title)
		g := guides[t.guideKey()]
		if !g.fresh() {
			pending = append(pending, row.ref())
		}
		if g == nil {
			continue
		}
		entry := release{Title: g.label(t.media.primary()), Ref: row.ref(), Kind: t.kind, Image: g.Image}
		if t.kind == "movie" {
			if strings.HasPrefix(g.Release, month+"-") {
				entry.Date = g.Release
				entry.Watched = len(t.history) > 0
				events = append(events, entry)
			}
			continue
		}
		for _, season := range g.Seasons {
			if season.Number == 0 {
				continue
			}
			for _, ep := range season.Episodes {
				if !strings.HasPrefix(ep.Date, month+"-") {
					continue
				}
				e := entry
				e.Date, e.Season, e.Number, e.Name = ep.Date, season.Number, ep.Number, ep.Name
				if local := t.localEpisode(season.Number, ep.Number); local != nil {
					e.Watched = len(local.history) > 0
				}
				events = append(events, e)
			}
		}
	}
	slices.SortFunc(events, func(a, b release) int {
		return cmp.Or(strings.Compare(a.Date, b.Date), strings.Compare(a.Title, b.Title), cmp.Compare(a.Season, b.Season), cmp.Compare(a.Number, b.Number))
	})
	respond(w, 200, map[string]any{"today": today, "month": month, "events": events, "pending": pending, "tracked": len(tracked)})
}

func (t *title) localEpisode(season, number int) *title {
	idx, ok := slices.BinarySearchFunc(t.episodes, number, func(ep *title, n int) int {
		e := ep.media.Episode
		return cmp.Or(cmp.Compare(e.Season, season), cmp.Compare(e.Number, n))
	})
	if !ok {
		return nil
	}
	return t.episodes[idx]
}
