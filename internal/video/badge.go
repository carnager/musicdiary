package video

import (
	"cmp"
	"context"
	"time"

	"musicdiary/internal/store"
)

// Shared is a title on a public badge. Art is a cached poster file or empty.
type Shared struct {
	Title, Detail, Art string
	Kind               string // movie, episode or show
	Plays              int
	Date               string // calendar day of the watch, never its time
}

type SharedStats struct {
	Label                    string
	Movies, Episodes, Series int
	Plays                    int
	Seconds                  int64
	Untimed                  int
	Top                      []Shared
}

// Build a separate catalogue so merging aliases can't add information from
// private lists, tracking or resume points to an incomplete watch record.
func (v *Module) shared(ctx context.Context, uid int64) (*catalog, error) {
	return v.sharedCache.load(ctx, v.st.DB(), v.st, uid, historySQL, uid)
}

func (v *Module) sharedTitle(ctx context.Context, provider *tmdbClient, t *title) Shared {
	t = cmp.Or(t.series, t)
	return Shared{Title: t.media.primary().label(), Kind: t.kind, Art: provider.cachedPoster(ctx, t)}
}

// SharedStats sums up a period. kind selects the titles in Top: "show",
// "movie" or both when empty.
func (v *Module) SharedStats(ctx context.Context, u *store.User, period, kind string, limit int) (*SharedStats, error) {
	rg, err := v.st.ParseRange(u.ID, period, "", "", "")
	if err != nil {
		return nil, err
	}
	if period == "all" {
		rg.From = 0
	}
	c, err := v.shared(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	guides, err := v.schedules(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	// Guides are saved under the title's identity in the full catalogue. Look
	// up just the minutes there, so nothing else can reach the badge.
	full, err := v.catalog(ctx, u.ID, v.st.DB())
	if err != nil {
		return nil, err
	}
	known := runtimes(guides)
	s := c.viewing(rg.From, rg.To, v.st.UserLocation(u.ID), func(r *record) int {
		if row := full.byRef[r.ref()]; row != nil {
			return known(row)
		}
		return 0
	})
	out := &SharedStats{Label: rg.Label, Movies: s.Movies, Episodes: s.Episodes, Series: s.Series, Plays: s.Plays, Seconds: s.Seconds, Untimed: s.Untimed}
	provider := v.provider(u.ID)
	for _, r := range s.ranks {
		if len(out.Top) == limit {
			break
		}
		if kind != "" && kind != r.Kind {
			continue
		}
		item := v.sharedTitle(ctx, provider, r.title)
		item.Plays = r.Count
		out.Top = append(out.Top, item)
	}
	return out, nil
}

// SharedRecent lists the latest watches.
func (v *Module) SharedRecent(ctx context.Context, u *store.User, limit int) ([]Shared, error) {
	c, err := v.shared(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	loc, provider := v.st.UserLocation(u.ID), v.provider(u.ID)
	out := []Shared{}
	for _, row := range c.rows[:min(len(c.rows), limit)] {
		item := v.sharedTitle(ctx, provider, row.title)
		e := row.event()
		item.Title, item.Detail, item.Kind = row.title.media.publicTitle(), e.Detail, e.Kind
		item.Date = time.Unix(row.at, 0).In(loc).Format(time.DateOnly)
		out = append(out, item)
	}
	return out, nil
}

// SharedLive needs the separate opt-in for live playback.
func (v *Module) SharedLive(ctx context.Context, u *store.User) (*Shared, error) {
	item, file, err := v.currentWatch(ctx, u.ID, true)
	if err != nil || item == nil {
		return nil, err
	}
	return &Shared{Title: item.Title, Detail: item.Detail, Kind: item.Kind, Art: file}, nil
}
