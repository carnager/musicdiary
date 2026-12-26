package server

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
	"musicdiary/internal/video"
)

func (s *Server) Enabled(name string) bool { return s.feeds[name] != nil }

func (s *Server) StartModuleWorkers(ctx context.Context) {
	if s.video != nil {
		go s.video.RunCalendar(ctx)
		go s.video.RunNames(ctx)
	}
}

func (s *Server) mount(spec string) error {
	s.feeds = make(map[string]diary.Feed)
	for _, name := range strings.Split(spec, ",") {
		name = strings.TrimSpace(name)
		if s.Enabled(name) {
			return fmt.Errorf("duplicate module %q", name)
		}
		switch name {
		case "music":
			s.musicRoutes()
			s.feeds[name] = s.musicFeed
		case "video":
			v, err := video.New(s.st, filepath.Join(filepath.Dir(s.tmpDir), "images", "tmdb"))
			if err != nil {
				return err
			}
			v.Routes(s.mux, func(h diary.Handler) http.HandlerFunc {
				return s.account(func(w http.ResponseWriter, r *http.Request) { h(w, r, actorFrom(r).ID) })
			})
			s.video = v
			s.mux.HandleFunc("GET /u/{user}/video/badge/{spec}", s.handleVideoBadge)
			s.feeds[name] = v.Feed
		default:
			return fmt.Errorf("unknown module %q (choose music, video or music,video)", name)
		}
		s.modules = append(s.modules, name)
	}
	return nil
}

func (s *Server) musicFeed(ctx context.Context, q diary.Query) ([]diary.Event, map[string]int64, error) {
	if q.Kind != "" && q.Kind != "track" {
		return nil, map[string]int64{"track": 0}, nil
	}
	filter := store.ListenQuery{UserID: q.UserID, Min: q.From, Max: q.To, Search: q.Search, Ascending: q.Ascending, Limit: q.Limit}
	if q.Ascending {
		filter.CursorAfter, filter.CursorAfterID = q.Before, q.BeforeID
	} else {
		filter.CursorBefore, filter.CursorBeforeID = q.Before, q.BeforeID
	}
	rows, err := s.st.Listens(ctx, filter)
	if err != nil {
		return nil, nil, err
	}
	events := make([]diary.Event, 0, len(rows))
	for _, l := range rows {
		image := fmt.Sprintf("/img/artist/%d", l.ArtistID)
		if l.AlbumID != 0 {
			image = fmt.Sprintf("/img/album/%d", l.AlbumID)
		}
		events = append(events, diary.Event{Module: "music", ID: l.ID, At: l.ListenedAt, Kind: "track", Title: l.Track, Detail: l.Artist, Album: l.Album, Link: fmt.Sprintf("/track/%d", l.TrackID), Image: image})
	}
	n, err := s.st.CountListens(ctx, filter)
	return events, map[string]int64{"track": n}, err
}

func (s *Server) handleDiary(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	only := params.Get("module")
	if only != "" && !s.Enabled(only) {
		apiError(w, 404, "unknown module")
		return
	}
	rg, err := s.rangeFrom(r)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	// The music statistics range starts at the first listen. Other diaries may predate it.
	if rg.Period == "all" {
		rg.From = 0
	}
	limit := int(qInt(r, "limit", 50))
	if limit < 1 || limit > 200 {
		apiError(w, 400, "invalid limit")
		return
	}
	q := diary.Query{UserID: actorFrom(r).ID, From: rg.From, To: rg.To, Limit: limit + 1, Search: params.Get("q"), Kind: params.Get("kind")}
	switch params.Get("order") {
	case "", "desc":
	case "asc":
		q.Ascending = true
	default:
		apiError(w, 400, "order must be asc or desc")
		return
	}
	var cursorModule string
	if cursor := params.Get("before"); cursor != "" {
		fields := strings.Split(cursor, ",")
		if len(fields) != 3 {
			apiError(w, 400, "invalid cursor")
			return
		}
		at, e1 := strconv.ParseInt(fields[0], 10, 64)
		id, e2 := strconv.ParseInt(fields[2], 10, 64)
		cursorModule = fields[1]
		if e1 != nil || e2 != nil || at < 1 || at > 253402300799 || id < 1 || !s.Enabled(cursorModule) {
			apiError(w, 400, "invalid cursor")
			return
		}
		q.Before, q.BeforeID = at, id
	}
	events := []diary.Event{}
	totals := map[string]int64{}
	for name, feed := range s.feeds {
		if only != "" && name != only {
			continue
		}
		// Sort by (time, module, local ID). At the cursor second, include
		// all rows of modules that are still to come in that order and none
		// of those already listed.
		sub := q
		if cursorModule != "" && name != cursorModule {
			sub.BeforeID = 0
			if q.Ascending && name > cursorModule {
				sub.Before--
			} else if !q.Ascending && name < cursorModule {
				sub.Before++
			}
		}
		entries, counts, err := feed(r.Context(), sub)
		if err != nil {
			serverError(w, err)
			return
		}
		events = append(events, entries...)
		for kind, n := range counts {
			totals[kind] += n
		}
	}
	slices.SortFunc(events, func(a, b diary.Event) int {
		if q.Ascending {
			a, b = b, a
		}
		return cmp.Or(cmp.Compare(b.At, a.At), cmp.Compare(b.Module, a.Module), cmp.Compare(b.ID, a.ID))
	})
	next := ""
	if len(events) > limit {
		events = events[:limit]
		last := events[limit-1]
		next = fmt.Sprintf("%d,%s,%d", last.At, last.Module, last.ID)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, map[string]any{"events": events, "totals": totals, "range": rg, "next": next})
}

func (s *Server) homeModule(uid int64) string {
	if len(s.modules) == 1 {
		return s.modules[0]
	}
	if name := s.st.UserHome(uid); s.Enabled(name) {
		return name
	}
	return "music"
}
