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
	Collected int `json:"collected"`
	Ratings   int `json:"ratings"`
}

type ranking struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
	Ref   string `json:"ref"`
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
	loc := v.st.UserLocation(uid)
	if period == "all" {
		rg.From = rg.To
		for _, row := range c.rows {
			if row.source == "history" {
				rg.From = min(rg.From, row.at)
			}
		}
	}
	counts := map[string]*totals{"movie": {}, "episode": {}, "show": {}}
	watched := map[*title]bool{}
	collected := map[*title]bool{}
	series := map[*title]*ranking{}
	var grid [7][24]int
	var most, streak, longest int
	var prevDay time.Time
	days := map[string]bool{}
	buckets := activityBuckets(&rg, loc)
	for _, row := range c.rows {
		t := row.title
		info := counts[t.kind]
		switch row.list {
		case "collection":
			collected[t] = true
			if t.series != nil {
				collected[t.series] = true
			}
		case "ratings":
			info.Ratings++
		}
		if row.source != "history" || row.at < rg.From || row.at >= rg.To {
			continue
		}
		info.Plays++
		watched[t] = true
		if t.series != nil {
			watched[t.series] = true
			if series[t.series] == nil {
				series[t.series] = &ranking{Name: t.series.media.Show.label(), Ref: row.ref()}
			}
			series[t.series].Count++
		}
		at := time.Unix(row.at, 0).In(loc)
		date := at.Format("2006-01-02")
		if !days[date] {
			days[date] = true
			if at.AddDate(0, 0, 1).Format("2006-01-02") == prevDay.Format("2006-01-02") {
				streak++
			} else {
				streak = 1
			}
			longest = max(longest, streak)
			prevDay = at
		}
		d, h := (int(at.Weekday())+6)%7, at.Hour()
		grid[d][h]++
		most = max(most, grid[d][h])
		key := date
		switch rg.Bucket {
		case "year":
			key = date[:4] + "-01-01"
		case "month":
			key = date[:7] + "-01"
		}
		idx, found := slices.BinarySearchFunc(buckets, key, func(b bucket, k string) int { return strings.Compare(b.Date, k) })
		if found {
			buckets[idx].Count++
			if t.kind == "movie" {
				buckets[idx].Movies++
			} else {
				buckets[idx].Episodes++
			}
		}
	}
	for t := range watched {
		counts[t.kind].Watched++
	}
	for t := range collected {
		counts[t.kind].Collected++
	}
	ranked := make([]*ranking, 0, len(series))
	for _, rank := range series {
		ranked = append(ranked, rank)
	}
	slices.SortFunc(ranked, func(a, b *ranking) int { return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Name, b.Name)) })
	movies, episodes := counts["movie"], counts["episode"]
	out := map[string]any{"movies": movies, "shows": counts["show"], "episodes": episodes, "total_plays": movies.Plays + episodes.Plays}
	if !strings.HasPrefix(r.URL.Path, "/trakt/") {
		out["range"] = rg
		out["days"] = len(days)
		out["longest_streak"] = longest
		out["rewatches"] = movies.Plays + episodes.Plays - movies.Watched - episodes.Watched
		out["clock"] = map[string]any{"grid": grid, "max": most}
		out["buckets"] = buckets
		out["series"] = ranked[:min(len(ranked), 10)]
	}
	respond(w, 200, out)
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
