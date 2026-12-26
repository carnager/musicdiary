package server

import (
	"context"
	"image"
	"image/color"
	_ "image/jpeg"
	"net/http"
	"os"
	"strings"
	"time"

	"musicdiary/internal/store"
	"musicdiary/internal/video"
)

// handleVideoBadge serves the Movies & TV badges. They need the public Movies
// & TV profile, whatever the music profile is set to.
func (s *Server) handleVideoBadge(w http.ResponseWriter, r *http.Request) {
	u := s.video.PublicUser(strings.TrimSpace(r.PathValue("user")))
	b, ok := parseBadge(r)
	if u == nil || !ok {
		http.NotFound(w, r)
		return
	}
	if !b.theme.HasAccent {
		b.theme.Accent = color.NRGBA{68, 199, 177, 255}
		if b.theme.Name == "light" {
			b.theme.Accent = color.NRGBA{8, 124, 112, 255}
		}
	}
	ctx, q := r.Context(), r.URL.Query()
	period := badgePeriod(q.Get("period"), "all")
	limit := min(max(int(qInt(r, "limit", 5)), 1), 10)
	kind := map[string]string{"": "", "all": "", "shows": "show", "movies": "movie"}
	titles, known := kind[q.Get("type")]
	mode := strings.ToLower(q.Get("mode"))

	var render func() ([]byte, error)
	key, live := "video:", false
	switch b.kind {
	case "now-watching":
		live = true
		render = func() ([]byte, error) { return s.watchingBadge(ctx, u, b) }
	case "recent":
		live = true
		render = func() ([]byte, error) { return s.recentWatchBadge(ctx, u, b, limit) }
	case "top":
		if titles == "" {
			titles = "show"
		}
		render = func() ([]byte, error) { return s.topWatchBadge(ctx, u, b, period, titles, limit) }
	case "stats":
		render = func() ([]byte, error) { return s.watchStatsBadge(ctx, u, b, period) }
	case "pill":
		live = mode == "" || mode == "now"
		render = func() ([]byte, error) { return s.watchPillBadge(ctx, u, b, mode, period) }
	case "collage":
		cols, rows := parseGrid(q.Get("grid"))
		cell := min(max(int(qInt(r, "size", 160)), 64), 300)
		render = func() ([]byte, error) {
			stats, err := s.video.SharedStats(ctx, u, period, titles, cols*rows)
			if err != nil {
				return nil, err
			}
			tiles := make([]collageTile, len(stats.Top))
			for i, t := range stats.Top {
				tiles[i] = collageTile{t.Title, "", int64(t.Plays), func(w, h int) image.Image { return posterArt(t, w, h) }}
			}
			return drawCollage(tiles, b.ext, cols, rows, cell, cell*3/2, q.Get("titles") == "1", q.Get("plays") == "1")
		}
	default:
		http.NotFound(w, r)
		return
	}
	if !known {
		http.Error(w, "type must be shows, movies or all", 400)
		return
	}
	// Saved guides change running times and posters without a new version, so
	// every entry expires.
	ttl, maxAge := 10*time.Minute, 300
	if live {
		ttl, maxAge = 15*time.Second, 30
		if item, err := s.video.SharedLive(ctx, u); err == nil && item != nil {
			key += item.Title + "|" + item.Detail + "|"
		}
	}
	s.serveBadge(w, r, u, b, key, maxAge, ttl, render)
}

// posterArt scales a cached poster, or draws a placeholder without one.
func posterArt(t video.Shared, w, h int) image.Image {
	if t.Art != "" {
		if f, err := os.Open(t.Art); err == nil {
			defer f.Close()
			if im, _, err := image.Decode(f); err == nil && !im.Bounds().Empty() {
				return resizeCover(im, w, h)
			}
		}
	}
	return placeholderArt("video", 0, t.Title, w, h)
}

func watchDetail(t video.Shared) string {
	if t.Detail != "" {
		return t.Detail
	}
	if t.Kind == "episode" {
		return "Episode"
	}
	return "Movie"
}

// Public dates are calendar days. The time of a watch stays private.
func badgeDay(date string, now time.Time) string {
	switch date {
	case now.Format(time.DateOnly):
		return "today"
	case now.AddDate(0, 0, -1).Format(time.DateOnly):
		return "yesterday"
	}
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return ""
	}
	if d.Year() == now.Year() {
		return d.Format("2 Jan")
	}
	return d.Format("2 Jan 2006")
}

// latestWatch is the live title or else the last watch.
func (s *Server) latestWatch(ctx context.Context, u *store.User) (item *video.Shared, live bool, err error) {
	if item, err = s.video.SharedLive(ctx, u); err != nil || item != nil {
		return item, item != nil, err
	}
	recent, err := s.video.SharedRecent(ctx, u, 1)
	if err != nil || len(recent) == 0 {
		return nil, false, err
	}
	return &recent[0], false, nil
}

func (s *Server) watchingBadge(ctx context.Context, u *store.User, b badgeSpec) ([]byte, error) {
	item, live, err := s.latestWatch(ctx, u)
	if err != nil {
		return nil, err
	}
	d := npBadgeData{User: u.Username, Status: "NO WATCHES YET", Track: "Nothing watched yet", Artist: "musicdiary", Live: live}
	if item == nil {
		item = &video.Shared{Title: "musicdiary"}
	} else {
		d.Track, d.Artist = item.Title, watchDetail(*item)
		d.Status = "NOW WATCHING"
		if !live {
			d.Status = "LAST WATCHED · " + strings.ToUpper(badgeDay(item.Date, time.Now().In(s.st.UserLocation(u.ID))))
		}
	}
	d.Art = posterArt(*item, 48, 72)
	return drawPlayingBadge(d, b.ext, b.theme, b.width)
}

func (s *Server) recentWatchBadge(ctx context.Context, u *store.User, b badgeSpec, limit int) ([]byte, error) {
	live, err := s.video.SharedLive(ctx, u)
	if err != nil {
		return nil, err
	}
	items, err := s.video.SharedRecent(ctx, u, limit)
	if err != nil {
		return nil, err
	}
	if live != nil {
		items = append([]video.Shared{*live}, items[:min(len(items), limit-1)]...)
	}
	now := time.Now().In(s.st.UserLocation(u.ID))
	rows := make([]recentRow, len(items))
	for i, item := range items {
		rows[i] = recentRow{Track: item.Title, Artist: watchDetail(item), Time: badgeDay(item.Date, now), Art: posterArt(item, 32, 32)}
	}
	if live != nil {
		rows[0].Time, rows[0].Live = "now", true
	}
	return drawRecentBadge("Recently watched", "No watches yet", rows, u, b.ext, b.theme, b.width)
}

func (s *Server) topWatchBadge(ctx context.Context, u *store.User, b badgeSpec, period, kind string, limit int) ([]byte, error) {
	stats, err := s.video.SharedStats(ctx, u, period, kind, limit)
	if err != nil {
		return nil, err
	}
	rows := make([]topRow, len(stats.Top))
	for i, t := range stats.Top {
		rows[i] = topRow{t.Title, int64(t.Plays), posterArt(t, 30, 30)}
	}
	heading := "Top series · "
	if kind == "movie" {
		heading = "Top movies · "
	}
	return drawTopBadge(heading+stats.Label, "No watches in this period", rows, 5, u, b.ext, b.theme, b.width)
}

// watchTime marks a total as partial when running times are missing.
func watchTime(stats *video.SharedStats) string {
	if stats.Seconds == 0 && stats.Untimed > 0 {
		return "—"
	}
	total := fmtDurShort(stats.Seconds)
	if stats.Untimed > 0 {
		total += "+"
	}
	return total
}

func (s *Server) watchStatsBadge(ctx context.Context, u *store.User, b badgeSpec, period string) ([]byte, error) {
	stats, err := s.video.SharedStats(ctx, u, period, "show", 1)
	if err != nil {
		return nil, err
	}
	cells := []badgeCell{
		{"Watch time", watchTime(stats)},
		{"Movies", fmtIntComma(int64(stats.Movies))},
		{"Episodes", fmtIntComma(int64(stats.Episodes))},
		{"Series", fmtIntComma(int64(stats.Series))},
	}
	footer := "Movies & TV"
	if len(stats.Top) > 0 {
		footer = "Top series: " + stats.Top[0].Title + " (" + fmtPlays(int64(stats.Top[0].Plays)) + ")"
	}
	return drawStatsBadge(stats.Label, cells, footer, u, b.ext, b.theme, b.width)
}

func (s *Server) watchPillBadge(ctx context.Context, u *store.User, b badgeSpec, mode, period string) ([]byte, error) {
	if mode == "" || mode == "now" {
		item, live, err := s.latestWatch(ctx, u)
		if err != nil {
			return nil, err
		}
		label, value := "last watched", "nothing yet"
		if live {
			label = "now watching"
		}
		if item != nil {
			value = item.Title
			if item.Detail != "" {
				value += " – " + item.Detail
			}
		}
		return drawPillBadge(label, value, live, b.ext, b.theme)
	}
	stats, err := s.video.SharedStats(ctx, u, period, "show", 1)
	if err != nil {
		return nil, err
	}
	label, value := "watch time", watchTime(stats)
	switch mode {
	case "movies":
		label, value = "movies watched", fmtIntComma(int64(stats.Movies))
	case "episodes":
		label, value = "episodes watched", fmtIntComma(int64(stats.Episodes))
	case "top-series":
		label, value = "top series", "—"
		if len(stats.Top) > 0 {
			value = stats.Top[0].Title
		}
	}
	if period != "all" {
		label += " (" + period + ")"
	}
	return drawPillBadge(label, value, false, b.ext, b.theme)
}
