package video

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"musicdiary/internal/store"
)

type genre struct {
	Name    string `json:"name"`
	Plays   int    `json:"plays"`
	Seconds int64  `json:"seconds"`
}

type milestone struct {
	Number int    `json:"number"`
	Ref    string `json:"ref"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"`
	At     int64  `json:"at"`
}

type monthTotal struct {
	Month   string   `json:"month"`
	Label   string   `json:"label"`
	Plays   int      `json:"plays"`
	Seconds int64    `json:"seconds"`
	Top     *ranking `json:"top"`
}

type busyDay struct {
	Date    string   `json:"date"`
	Plays   int      `json:"plays"`
	Seconds int64    `json:"seconds"`
	Top     *ranking `json:"top,omitempty"`
}

// report is the video counterpart of the music report.
func (v *Module) report(w http.ResponseWriter, r *http.Request, uid int64) {
	q := r.URL.Query()
	period := cmp.Or(q.Get("period"), "week")
	if period != "week" && period != "month" && period != "year" {
		fail(w, 400, "report period must be week, month or year")
		return
	}
	rg, err := v.st.ParseRange(uid, period, q.Get("date"), "", "")
	if err != nil {
		fail(w, 400, err.Error())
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
	loc, minutes := v.st.UserLocation(uid), runtimes(guides)
	s := c.viewing(rg.From, rg.To, loc, minutes)
	previous := c.viewing(rg.PrevFrom, rg.PrevTo, loc, minutes)
	for _, rank := range s.ranks {
		rank.describe(guides)
	}
	buckets := s.activity(&rg, loc) // also sets rg.Bucket
	days := float64(min(rg.To, time.Now().Unix())-rg.From) / 86400
	out := map[string]any{
		"range": rg, "current": s.totalTime, "previous": previous.totalTime,
		"per_day": float64(s.Plays) / max(days, 1), "longest_streak": s.streak,
		"series": s.top("show", 10), "movies": s.top("movie", 12), "new_titles": s.newest(12),
		"genres": s.genres(guides), "release": s.releases(guides),
		"buckets": buckets, "clock": map[string]any{"grid": s.grid, "max": s.most},
		"habits": s.habits(), "busiest": s.busiest(), "binge": s.binge(),
		"milestones": c.milestones(rg.From, rg.To),
		"pending":    missingGuides(guides, v.st.Setting("tmdb_token") != "", s, previous),
	}
	if period == "year" {
		out["months"] = c.months(rg, loc, minutes, guides)
	}
	respond(w, 200, out)
}

// newest lists the movies and series started in the period, latest first.
func (s *viewing) newest(limit int) []*ranking {
	out := []*ranking{}
	for _, r := range s.ranks {
		if r.New {
			out = append(out, r)
		}
	}
	slices.SortStableFunc(out, func(a, b *ranking) int { return cmp.Compare(b.title.firstWatch(), a.title.firstWatch()) })
	return out[:min(len(out), limit)]
}

func (s *viewing) genres(guides map[string]*schedule) []*genre {
	out := []*genre{}
	byName := map[string]*genre{}
	for _, r := range s.ranks {
		g := guides[r.title.guideKey()]
		if g == nil {
			continue
		}
		for _, name := range g.Genres {
			if byName[name] == nil {
				byName[name] = &genre{Name: name}
				out = append(out, byName[name])
			}
			byName[name].Plays += r.Count
			byName[name].Seconds += r.Seconds
		}
	}
	slices.SortStableFunc(out, func(a, b *genre) int {
		return cmp.Or(cmp.Compare(b.Plays, a.Plays), cmp.Compare(b.Seconds, a.Seconds), strings.Compare(a.Name, b.Name))
	})
	return out[:min(len(out), 8)]
}

// releases compares release years, counting each title once.
func (s *viewing) releases(guides map[string]*schedule) map[string]any {
	type dated struct {
		*ranking
		Year int `json:"year"`
	}
	var titles []dated
	sum := 0
	for _, r := range s.ranks {
		if r.Kind == "episode" {
			continue
		}
		year := r.title.media.primary().Year
		if g := guides[r.title.guideKey()]; g != nil {
			year = cmp.Or(g.Year, year)
		}
		if year > 0 {
			titles = append(titles, dated{r, year})
			sum += year
		}
	}
	if len(titles) == 0 {
		return nil
	}
	slices.SortStableFunc(titles, func(a, b dated) int { return cmp.Compare(a.Year, b.Year) })
	return map[string]any{"average": (sum + len(titles)/2) / len(titles), "oldest": titles[0], "newest": titles[len(titles)-1]}
}

// habits names the favourite part of the day, with the same hours and labels
// as the music report.
func (s *viewing) habits() map[string]any {
	if s.Plays == 0 {
		return nil
	}
	parts := []struct {
		name string
		n    int
	}{{"Early bird", 0}, {"Daytime viewer", 0}, {"Evening viewer", 0}, {"Night owl", 0}}
	weekend := 0
	for day, hours := range s.grid {
		for hour, n := range hours {
			part := 3
			switch {
			case hour >= 5 && hour < 12:
				part = 0
			case hour >= 12 && hour < 18:
				part = 1
			case hour >= 18 && hour < 23:
				part = 2
			}
			parts[part].n += n
			if day >= 5 {
				weekend += n
			}
		}
	}
	best := parts[0]
	for _, p := range parts[1:] {
		if p.n > best.n {
			best = p
		}
	}
	return map[string]any{
		"day_part": best.name, "day_part_share": float64(best.n) / float64(s.Plays),
		"weekend_share": float64(weekend) / float64(s.Plays),
	}
}

func (s *viewing) busiest() *busyDay {
	var best *busyDay
	for date, day := range s.days {
		if best == nil || cmp.Or(cmp.Compare(day.plays, best.Plays), cmp.Compare(day.seconds, best.Seconds), strings.Compare(date, best.Date)) > 0 {
			best = &busyDay{Date: date, Plays: day.plays, Seconds: day.seconds}
		}
	}
	return best
}

// binge is the most episodes of one series in a day.
func (s *viewing) binge() *busyDay {
	best := &busyDay{Plays: 2}
	for date, day := range s.days {
		for rank, n := range day.ranks {
			if rank.Kind == "show" && (n > best.Plays || n == best.Plays && best.Top != nil && (date > best.Date || date == best.Date && rank.Name < best.Top.Name)) {
				best = &busyDay{Date: date, Plays: n, Top: rank}
			}
		}
	}
	if best.Top == nil {
		return nil
	}
	return best
}

// milestones numbers every watch of the account and picks the round ones.
func (c *catalog) milestones(from, to int64) []milestone {
	out := []milestone{}
	n := 0
	for _, row := range slices.Backward(c.rows) {
		if row.source != "history" {
			continue
		}
		n++
		if row.at < from || row.at >= to || n != 1 && n != 50 && n != 100 && n != 250 && n%500 != 0 {
			continue
		}
		e := row.event()
		out = append(out, milestone{Number: n, Ref: row.ref(), Title: e.Title, Detail: e.Detail, At: row.at})
	}
	slices.Reverse(out)
	return out
}

func (c *catalog) months(rg store.Range, loc *time.Location, minutes func(*record) int, guides map[string]*schedule) []monthTotal {
	out := []monthTotal{}
	end := min(rg.To, time.Now().Unix())
	for start := time.Unix(rg.From, 0).In(loc); start.Unix() < end; start = start.AddDate(0, 1, 0) {
		s := c.viewing(start.Unix(), start.AddDate(0, 1, 0).Unix(), loc, minutes)
		m := monthTotal{Month: start.Format("2006-01"), Label: start.Format("Jan"), Plays: s.Plays, Seconds: s.Seconds}
		if len(s.ranks) > 0 {
			m.Top = s.ranks[0]
			m.Top.describe(guides)
		}
		out = append(out, m)
	}
	return out
}
