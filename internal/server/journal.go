package server

import (
	"math"
	"net/http"
	"slices"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

type journalDay struct {
	Date    string              `json:"date"`
	Music   *store.ListeningDay `json:"music,omitempty"`
	Watches []diary.Event       `json:"watches"` // in the order they were watched
}

const journalPage = 20

// handleJournal lists the days with entries. Watches are complete, listens are
// summed up. The cursor is the last day of the previous page.
func (s *Server) handleJournal(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	rg, err := s.rangeFrom(r)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	if rg.Period == "all" {
		rg.From = 0
	}
	order := params.Get("order")
	if order != "" && order != "asc" && order != "desc" {
		apiError(w, 400, "order must be asc or desc")
		return
	}
	ascending := order == "asc"
	uid := actorFrom(r).ID
	loc := s.st.UserLocation(uid)
	bounds := func(t time.Time) (from, to int64) {
		y, m, d := t.Date()
		return time.Date(y, m, d, 0, 0, 0, 0, loc).Unix(), time.Date(y, m, d+1, 0, 0, 0, 0, loc).Unix()
	}
	from, to := rg.From, rg.To
	if before := params.Get("before"); before != "" {
		t, err := time.ParseInLocation(time.DateOnly, before, loc)
		if err != nil {
			apiError(w, 400, "invalid cursor")
			return
		}
		start, end := bounds(t)
		if ascending {
			from = max(from, end)
		} else {
			to = min(to, start)
		}
	}

	totals := map[string]int64{}
	var watches []diary.Event
	if s.video != nil {
		all, counts, err := s.video.Feed(r.Context(), diary.Query{UserID: uid, From: rg.From, To: rg.To, Limit: math.MaxInt, Ascending: ascending})
		if err != nil {
			serverError(w, err)
			return
		}
		totals = counts
		watches = slices.DeleteFunc(all, func(e diary.Event) bool { return e.At < from || e.At >= to })
	}
	music := s.Enabled("music")
	if music {
		if totals["track"], err = s.st.CountListens(r.Context(), store.ListenQuery{UserID: uid, Min: rg.From, Max: rg.To}); err != nil {
			serverError(w, err)
			return
		}
	}

	days := []journalDay{}
	next := ""
	for {
		var at int64
		if music {
			if at, err = s.st.NextListen(r.Context(), uid, from, to, ascending); err != nil {
				serverError(w, err)
				return
			}
		}
		if len(watches) > 0 && (at == 0 || ascending == (watches[0].At < at)) {
			at = watches[0].At
		}
		if at == 0 {
			break
		}
		if len(days) == journalPage {
			next = days[journalPage-1].Date
			break
		}
		date := time.Unix(at, 0).In(loc)
		start, end := bounds(date)
		day := journalDay{Date: date.Format(time.DateOnly), Watches: []diary.Event{}}
		n := 0
		for n < len(watches) && watches[n].At >= start && watches[n].At < end {
			n++
		}
		day.Watches = append(day.Watches, watches[:n]...)
		watches = watches[n:]
		if !ascending {
			slices.Reverse(day.Watches)
		}
		if music {
			sum, err := s.st.ListeningDay(r.Context(), uid, max(start, rg.From), min(end, rg.To))
			if err != nil {
				serverError(w, err)
				return
			}
			if sum.Listens > 0 {
				day.Music = &sum
			}
		}
		days = append(days, day)
		if ascending {
			from = end
		} else {
			to = start
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"days": days, "totals": totals, "range": rg, "next": next})
}
