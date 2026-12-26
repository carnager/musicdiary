package video

import (
	"cmp"
	"slices"
	"time"
)

// totalTime sums up the watches of one period. Running times come from saved
// guides, so Untimed counts the plays that Seconds leaves out.
type totalTime struct {
	Plays     int   `json:"plays"`
	Movies    int   `json:"movies"`
	Episodes  int   `json:"episodes"`
	Series    int   `json:"series"`
	New       int   `json:"new"` // movies and series seen for the first time
	Rewatches int   `json:"rewatches"`
	Days      int   `json:"days"`
	Seconds   int64 `json:"seconds"`
	Untimed   int   `json:"untimed"`
}

type ranking struct {
	Name    string `json:"name"`
	Count   int    `json:"count"`
	Ref     string `json:"ref"`
	Kind    string `json:"kind"`
	Seconds int64  `json:"seconds"`
	Image   string `json:"image,omitempty"`
	Rating  int    `json:"rating,omitempty"`
	New     bool   `json:"new"`

	title *title
	row   *record
}

type dayTotal struct {
	plays   int
	seconds int64
	ranks   map[*ranking]int
}

// viewing is what one account watched in [from, to).
type viewing struct {
	totalTime
	rows    []*record // newest first
	watched map[*title]bool
	ranks   []*ranking // movies and series, most played first
	days    map[string]*dayTotal
	streak  int
	grid    [7][24]int
	most    int
}

func (c *catalog) viewing(from, to int64, loc *time.Location, minutes func(*record) int) *viewing {
	s := &viewing{watched: map[*title]bool{}, days: map[string]*dayTotal{}}
	ranks := map[*title]*ranking{}
	streak, prevDay := 0, ""
	for _, row := range c.rows {
		if row.source != "history" || row.at < from || row.at >= to {
			continue
		}
		t := row.title
		s.rows = append(s.rows, row)
		s.watched[t] = true
		s.Plays++
		if t.kind == "movie" {
			s.Movies++
		} else {
			s.Episodes++
		}
		if row != t.history[len(t.history)-1] {
			s.Rewatches++
		}
		seconds := int64(minutes(row)) * 60
		s.Seconds += seconds
		if seconds == 0 {
			s.Untimed++
		}

		main := cmp.Or(t.series, t)
		rank := ranks[main]
		if rank == nil {
			rank = &ranking{Name: main.media.primary().label(), Ref: row.ref(), Kind: main.kind, New: main.firstWatch() >= from, title: main, row: row}
			if rating := main.lists["ratings"]; rating != nil {
				rank.Rating = rating.rating
			}
			ranks[main] = rank
			s.ranks = append(s.ranks, rank)
			if main.kind == "show" {
				s.Series++
				s.watched[main] = true
			}
			if rank.New {
				s.New++
			}
		}
		rank.Count++
		rank.Seconds += seconds

		at := time.Unix(row.at, 0).In(loc)
		date := at.Format(time.DateOnly)
		day := s.days[date]
		if day == nil {
			day = &dayTotal{ranks: map[*ranking]int{}}
			s.days[date] = day
			// Rows run backwards in time.
			if at.AddDate(0, 0, 1).Format(time.DateOnly) == prevDay {
				streak++
			} else {
				streak = 1
			}
			s.streak = max(s.streak, streak)
			prevDay = date
		}
		day.plays++
		day.seconds += seconds
		day.ranks[rank]++
		d, h := (int(at.Weekday())+6)%7, at.Hour()
		s.grid[d][h]++
		s.most = max(s.most, s.grid[d][h])
	}
	s.Days = len(s.days)
	// The latest watch comes first among equals.
	slices.SortStableFunc(s.ranks, func(a, b *ranking) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), cmp.Compare(b.Rating, a.Rating))
	})
	return s
}

// top returns the most watched titles of a kind.
func (s *viewing) top(kind string, limit int) []*ranking {
	out := []*ranking{}
	for _, r := range s.ranks {
		if len(out) == limit {
			break
		}
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

// firstWatch covers all episodes of a series.
func (t *title) firstWatch() int64 {
	var first int64
	if n := len(t.history); n > 0 {
		first = t.history[n-1].at
	}
	for _, ep := range t.episodes {
		if at := ep.firstWatch(); at > 0 && (first == 0 || at < first) {
			first = at
		}
	}
	return first
}

// runtimes looks up the minutes of a movie or regular episode in the saved
// guides. Zero means unknown.
func runtimes(guides map[string]*schedule) func(*record) int {
	type number struct{ season, episode int }
	shows := map[*title]map[number]int{}
	return func(r *record) int {
		t := r.title
		if t.series == nil {
			if g := guides[t.guideKey()]; g != nil && t.kind == "movie" {
				return g.Runtime
			}
			return 0
		}
		episodes, known := shows[t.series]
		if !known {
			episodes = map[number]int{}
			if g := guides[t.series.guideKey()]; g != nil {
				for _, season := range g.Seasons {
					for _, ep := range season.Episodes {
						episodes[number{season.Number, ep.Number}] = ep.Runtime
					}
				}
			}
			shows[t.series] = episodes
		}
		e := t.media.Episode
		return episodes[number{e.Season, e.Number}]
	}
}

// describe adds what the guide knows about a title.
func (r *ranking) describe(guides map[string]*schedule) {
	if g := guides[r.title.guideKey()]; g != nil {
		r.Name, r.Image = g.label(r.title.media.primary()), g.Image
	}
}

// missingGuides lists a reference for each title without a saved guide. The page
// requests those one by one, so reading a report never waits for TMDB.
func missingGuides(guides map[string]*schedule, enabled bool, periods ...*viewing) []string {
	out := []string{}
	if !enabled {
		return out
	}
	seen := map[*title]bool{}
	for _, s := range periods {
		if s == nil {
			continue
		}
		for _, r := range s.ranks {
			if r.Kind == "episode" || seen[r.title] || guides[r.title.guideKey()] != nil {
				continue
			}
			seen[r.title] = true
			out = append(out, r.Ref)
		}
	}
	return out
}
