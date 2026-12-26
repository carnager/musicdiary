package video

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"musicdiary/internal/store"
)

type totals struct {
	Plays     int `json:"plays"`
	Watched   int `json:"watched"`
	Minutes   int `json:"minutes"`
	Collected int `json:"collected"`
	Ratings   int `json:"ratings"`
}

type bucket struct {
	Label    string `json:"label"`
	Date     string `json:"date"`
	Count    int    `json:"listens"`
	Movies   int    `json:"movies"`
	Episodes int    `json:"episodes"`
}

func (v *Module) stats(w http.ResponseWriter, r *http.Request, uid int64) {
	q := r.URL.Query()
	period := cmp.Or(q.Get("period"), "all")
	if strings.HasPrefix(r.URL.Path, "/trakt/") {
		period = "all"
	}
	rg, err := v.st.ParseRange(uid, period, q.Get("date"), q.Get("from"), q.Get("to"))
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
	if period == "all" {
		rg.From = rg.To
		for _, row := range c.rows {
			if row.source == "history" {
				rg.From = min(rg.From, row.at)
			}
		}
	}
	s := c.viewing(rg.From, rg.To, loc, minutes)
	counts := map[string]*totals{"movie": {}, "episode": {}, "show": {}}
	collected := map[*title]bool{}
	for _, row := range c.rows {
		switch row.list {
		case "collection":
			collected[row.title] = true
			if row.title.series != nil {
				collected[row.title.series] = true
			}
		case "ratings":
			counts[row.title.kind].Ratings++
		}
	}
	for t := range s.watched {
		counts[t.kind].Watched++
	}
	for t := range collected {
		counts[t.kind].Collected++
	}
	movies, episodes := counts["movie"], counts["episode"]
	movies.Plays, episodes.Plays = s.Movies, s.Episodes
	for _, row := range s.rows {
		counts[row.title.kind].Minutes += minutes(row)
	}
	out := map[string]any{"movies": movies, "shows": counts["show"], "episodes": episodes, "total_plays": s.Plays}
	if !strings.HasPrefix(r.URL.Path, "/trakt/") {
		series := s.top("show", 10)
		for _, rank := range series {
			rank.describe(guides)
		}
		out["days"] = s.Days
		out["seconds"] = s.Seconds
		out["untimed"] = s.Untimed
		out["longest_streak"] = s.streak
		out["rewatches"] = s.Rewatches
		out["clock"] = map[string]any{"grid": s.grid, "max": s.most}
		out["buckets"] = s.activity(&rg, loc)
		out["range"] = rg
		out["series"] = series
		out["pending"] = missingGuides(guides, v.st.Setting("tmdb_token") != "", s)
	}
	respond(w, 200, out)
}

// activity fills the chart of a period and sets its bucket size.
func (s *viewing) activity(rg *store.Range, loc *time.Location) []bucket {
	buckets := activityBuckets(rg, loc)
	for _, row := range s.rows {
		key := time.Unix(row.at, 0).In(loc).Format(time.DateOnly)
		switch rg.Bucket {
		case "year":
			key = key[:4] + "-01-01"
		case "month":
			key = key[:7] + "-01"
		}
		idx, found := slices.BinarySearchFunc(buckets, key, func(b bucket, k string) int { return strings.Compare(b.Date, k) })
		if !found {
			continue
		}
		buckets[idx].Count++
		if row.title.kind == "movie" {
			buckets[idx].Movies++
		} else {
			buckets[idx].Episodes++
		}
	}
	return buckets
}

// Use calendar boundaries in the account's time zone, including DST days.
func activityBuckets(rg *store.Range, loc *time.Location) []bucket {
	from, to := time.Unix(rg.From, 0).In(loc), time.Unix(rg.To, 0).In(loc)
	year, month, day := from.Date()
	dy, dm, dd := 0, 0, 1
	layout := "2 Jan"
	rg.Bucket = "day"
	if to.After(from.AddDate(0, 2, 0)) {
		day = 1
		dm, dd = 1, 0
		rg.Bucket, layout = "month", "Jan 06"
	}
	if to.After(from.AddDate(3, 0, 0)) {
		month = time.January
		dy, dm = 1, 0
		rg.Bucket, layout = "year", "2006"
	}
	out := []bucket{}
	for d := time.Date(year, month, day, 12, 0, 0, 0, loc); d.Before(to); d = d.AddDate(dy, dm, dd) {
		out = append(out, bucket{Date: d.Format("2006-01-02"), Label: d.Format(layout)})
	}
	return out
}
