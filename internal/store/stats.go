package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// ErrRangeTooLarge is returned when a requested timeline would produce too many buckets.
var ErrRangeTooLarge = errors.New("range too large for requested bucket unit")

const maxBuckets = 2000

// Range is a half open time interval [From, To) with its preceding interval
// of the same length, used for comparisons.
type Range struct {
	Period   string `json:"period"`
	From     int64  `json:"from"`
	To       int64  `json:"to"`
	PrevFrom int64  `json:"prev_from"`
	PrevTo   int64  `json:"prev_to"`
	Label    string `json:"label"`
	Anchor   string `json:"anchor"`         // YYYY-MM-DD inside the range
	PrevDate string `json:"prev,omitempty"` // anchor of the previous range
	NextDate string `json:"next,omitempty"` // anchor of the next range (empty if future)
	Bucket   string `json:"bucket"`         // hour, day, week, month, year
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func startOfWeek(t time.Time) time.Time {
	t = startOfDay(t)
	wd := (int(t.Weekday()) + 6) % 7 // monday = 0
	return t.AddDate(0, 0, -wd)
}

// ParseRange builds a range for userID. period is one of day, week, month,
// year, all, 7d, 30d, 90d, 365d or custom (using from/to as YYYY-MM-DD).
// anchor is a YYYY-MM-DD date selecting which calendar period is shown.
func (s *Store) ParseRange(userID int64, period, anchor, from, to string) (Range, error) {
	loc := s.UserLocation(userID)
	now := time.Now().In(loc)
	at := now
	if anchor != "" {
		t, err := time.ParseInLocation("2006-01-02", anchor, loc)
		if err != nil {
			return Range{}, fmt.Errorf("bad date %q", anchor)
		}
		if t.Year() < 1970 || t.Year() > 2100 {
			return Range{}, fmt.Errorf("date %q out of range", anchor)
		}
		at = t
	}
	var start, end, pstart time.Time
	r := Range{Period: period}
	switch period {
	case "day":
		start = startOfDay(at)
		end = start.AddDate(0, 0, 1)
		pstart = start.AddDate(0, 0, -1)
		r.Label = start.Format("Monday, 2 January 2006")
		r.Bucket = "hour"
	case "", "week":
		r.Period = "week"
		start = startOfWeek(at)
		end = start.AddDate(0, 0, 7)
		pstart = start.AddDate(0, 0, -7)
		_, wk := start.ISOWeek()
		r.Label = fmt.Sprintf("Week %d · %s – %s", wk, start.Format("2 Jan"), end.AddDate(0, 0, -1).Format("2 Jan 2006"))
		r.Bucket = "day"
	case "month":
		start = time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, loc)
		end = start.AddDate(0, 1, 0)
		pstart = start.AddDate(0, -1, 0)
		r.Label = start.Format("January 2006")
		r.Bucket = "day"
	case "year":
		start = time.Date(at.Year(), 1, 1, 0, 0, 0, 0, loc)
		end = start.AddDate(1, 0, 0)
		pstart = start.AddDate(-1, 0, 0)
		r.Label = strconv.Itoa(at.Year())
		r.Bucket = "month"
	case "7d", "30d", "90d", "365d":
		days, _ := strconv.Atoi(period[:len(period)-1])
		end = startOfDay(now).AddDate(0, 0, 1)
		start = end.AddDate(0, 0, -days)
		pstart = start.AddDate(0, 0, -days)
		r.Label = fmt.Sprintf("Last %d days", days)
		r.Bucket = "day"
		if days > 90 {
			r.Bucket = "week"
		}
	case "all":
		var first int64
		s.db.QueryRow(`SELECT coalesce(min(listened_at),0) FROM listens WHERE user_id=?`, userID).Scan(&first)
		if first == 0 {
			first = now.Unix()
		}
		start = startOfDay(time.Unix(first, 0).In(loc))
		end = startOfDay(now).AddDate(0, 0, 1)
		pstart = start
		r.Label = "All time"
		r.Bucket = "month"
		if end.Sub(start) > 6*365*24*time.Hour {
			r.Bucket = "year"
		}
	case "custom":
		f, err1 := time.ParseInLocation("2006-01-02", from, loc)
		t, err2 := time.ParseInLocation("2006-01-02", to, loc)
		if err1 != nil || err2 != nil || !t.After(f.Add(-time.Second)) {
			return Range{}, fmt.Errorf("custom range needs from and to as YYYY-MM-DD")
		}
		if f.Year() < 1970 || t.Year() > 2100 {
			return Range{}, fmt.Errorf("custom range dates must be between 1970 and 2100")
		}
		start, end = f, t.AddDate(0, 0, 1)
		pstart = start.Add(-end.Sub(start))
		r.Label = fmt.Sprintf("%s – %s", f.Format("2 Jan 2006"), t.Format("2 Jan 2006"))
		days := end.Sub(start).Hours() / 24
		switch {
		case days <= 2:
			r.Bucket = "hour"
		case days <= 62:
			r.Bucket = "day"
		case days <= 400:
			r.Bucket = "week"
		case days <= 365*6:
			r.Bucket = "month"
		default:
			r.Bucket = "year"
		}
	default:
		return Range{}, fmt.Errorf("unknown period %q", period)
	}
	r.From, r.To = start.Unix(), end.Unix()
	r.PrevFrom, r.PrevTo = pstart.Unix(), start.Unix()
	r.Anchor = start.Format("2006-01-02")
	switch period {
	case "day", "", "week", "month", "year":
		r.PrevDate = pstart.Format("2006-01-02")
		if end.Before(now) {
			r.NextDate = end.Format("2006-01-02")
		}
	}
	return r, nil
}

// --- overview ---------------------------------------------------------------

type Totals struct {
	Listens        int64   `json:"listens"`
	Artists        int64   `json:"artists"`
	Albums         int64   `json:"albums"`
	Tracks         int64   `json:"tracks"`
	Seconds        int64   `json:"seconds"`
	EstimatedShare float64 `json:"estimated_share"` // share of listens without known duration
	NewArtists     int64   `json:"new_artists"`
	NewAlbums      int64   `json:"new_albums"`
	NewTracks      int64   `json:"new_tracks"`
	Loved          int64   `json:"loved"`
	ActiveDays     int64   `json:"active_days"`
}

const fallbackTrackSeconds = 210

func (s *Store) totals(ctx context.Context, userID, from, to int64) (Totals, error) {
	var t Totals
	var known, secs sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT count(*),
		(SELECT count(DISTINCT artist_id) FROM listen_artists WHERE user_id=?1 AND listened_at>=?2 AND listened_at<?3),
		count(DISTINCT l.album_id), count(DISTINCT l.track_id),
		count(tr.duration_ms), sum(tr.duration_ms)/1000
		FROM listens l JOIN tracks tr ON tr.id=l.track_id WHERE l.user_id=?1 AND l.listened_at>=?2 AND l.listened_at<?3`, userID, from, to).
		Scan(&t.Listens, &t.Artists, &t.Albums, &t.Tracks, &known, &secs)
	if err != nil {
		return t, err
	}
	unknown := t.Listens - known.Int64
	t.Seconds = secs.Int64 + unknown*fallbackTrackSeconds
	if t.Listens > 0 {
		t.EstimatedShare = float64(unknown) / float64(t.Listens)
	}
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_artists WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, from, to).Scan(&t.NewArtists)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_albums WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, from, to).Scan(&t.NewAlbums)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_tracks WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, from, to).Scan(&t.NewTracks)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_tracks WHERE user_id=? AND loved_at>=? AND loved_at<?`, userID, from, to).Scan(&t.Loved)
	days := map[string]struct{}{}
	err = s.eachListenTime(ctx, userID, from, to, func(ts time.Time) { days[ts.Format("20060102")] = struct{}{} })
	t.ActiveDays = int64(len(days))
	return t, err
}

type Overview struct {
	Range    Range   `json:"range"`
	Current  Totals  `json:"current"`
	Previous *Totals `json:"previous,omitempty"`
	PerDay   float64 `json:"per_day"`
	TopHour  int     `json:"top_hour"`
	TopDay   string  `json:"top_weekday"`
	Streak   int     `json:"longest_streak"`
	Busiest  *struct {
		Date    string `json:"date"`
		Listens int    `json:"listens"`
	} `json:"busiest_day,omitempty"`
}

func (s *Store) Overview(ctx context.Context, userID int64, r Range) (*Overview, error) {
	o := &Overview{Range: r}
	var err error
	if o.Current, err = s.totals(ctx, userID, r.From, r.To); err != nil {
		return nil, err
	}
	if r.Period != "all" {
		p, err := s.totals(ctx, userID, r.PrevFrom, r.PrevTo)
		if err != nil {
			return nil, err
		}
		o.Previous = &p
	}
	end := r.To
	if now := time.Now().Unix(); end > now {
		end = now
	}
	if days := float64(end-r.From) / 86400; days > 0 {
		o.PerDay = float64(o.Current.Listens) / days
	}
	hours := make([]int, 24)
	wds := make([]int, 7)
	perDay := map[string]int{}
	s.eachListenTime(ctx, userID, r.From, r.To, func(t time.Time) {
		hours[t.Hour()]++
		wds[t.Weekday()]++
		perDay[t.Format("2006-01-02")]++
	})
	o.TopHour = argmax(hours)
	o.TopDay = time.Weekday(argmax(wds)).String()
	keys := make([]string, 0, len(perDay))
	for k := range perDay {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	streak, prev := 0, time.Time{}
	for _, k := range keys {
		d, _ := time.Parse("2006-01-02", k)
		if !prev.IsZero() && d.Sub(prev) == 24*time.Hour {
			streak++
		} else {
			streak = 1
		}
		if streak > o.Streak {
			o.Streak = streak
		}
		prev = d
		if o.Busiest == nil || perDay[k] > o.Busiest.Listens {
			o.Busiest = &struct {
				Date    string `json:"date"`
				Listens int    `json:"listens"`
			}{k, perDay[k]}
		}
	}
	return o, nil
}

func argmax(v []int) int {
	best := 0
	for i := range v {
		if v[i] > v[best] {
			best = i
		}
	}
	return best
}

func (s *Store) eachListenTime(ctx context.Context, userID, from, to int64, fn func(time.Time)) error {
	loc := s.UserLocation(userID)
	rows, err := s.db.QueryContext(ctx, `SELECT listened_at FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, from, to)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ts int64
	for rows.Next() {
		if err := rows.Scan(&ts); err != nil {
			return err
		}
		fn(time.Unix(ts, 0).In(loc))
	}
	return rows.Err()
}

// --- top lists --------------------------------------------------------------

type TopItem struct {
	Rank     int         `json:"rank"`
	PrevRank *int        `json:"prev_rank,omitempty"` // nil = not played in previous range
	IsNew    bool        `json:"is_new,omitempty"`    // first ever listen falls in this range
	ID       int64       `json:"id"`
	Name     string      `json:"name"`
	ArtistID int64       `json:"artist_id,omitempty"`
	Artist   string      `json:"artist,omitempty"`
	AlbumID  int64       `json:"album_id,omitempty"`
	Plays    int64       `json:"plays"`
	Seconds  int64       `json:"seconds"`
	HasImage bool        `json:"has_image"`
	Loved    bool        `json:"loved,omitempty"`
	MBID     *string     `json:"mbid,omitempty"`
	Artists  []ArtistRef `json:"artists,omitempty"`
}

type TopList struct {
	Range Range     `json:"range"`
	Kind  string    `json:"kind"`
	Total int64     `json:"total"`
	Items []TopItem `json:"items"`
}

func (s *Store) topQuery(kind string) (string, error) {
	switch kind {
	case "artists":
		return `SELECT la.artist_id, a.name, 0, '', 0, count(*) c, sum(coalesce(t.duration_ms, 210000))/1000, a.image IS NOT NULL, 0, a.mbid, coalesce(ua.first_listen, 0)
			FROM listen_artists la JOIN artists a ON a.id=la.artist_id
			LEFT JOIN user_artists ua ON ua.user_id=la.user_id AND ua.artist_id=a.id
			JOIN listens l ON l.id=la.listen_id JOIN tracks t ON t.id=l.track_id
			WHERE la.user_id=? AND la.listened_at>=? AND la.listened_at<? GROUP BY la.artist_id ORDER BY c DESC, a.name LIMIT ? OFFSET ?`, nil
	case "albums":
		return `SELECT l.album_id, al.title, a.id, a.name, 0, count(*) c, sum(coalesce(t.duration_ms, 210000))/1000, al.image IS NOT NULL, 0, al.mbid, coalesce(ua.first_listen, 0)
			FROM listens l JOIN albums al ON al.id=l.album_id
			LEFT JOIN user_albums ua ON ua.user_id=l.user_id AND ua.album_id=al.id
			JOIN artists a ON a.id=al.artist_id JOIN tracks t ON t.id=l.track_id
			WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? AND l.album_id IS NOT NULL GROUP BY l.album_id ORDER BY c DESC, al.title LIMIT ? OFFSET ?`, nil
	case "tracks":
		return `SELECT l.track_id, t.title, a.id, t.credit, coalesce(max(l.album_id),0), count(*) c, sum(coalesce(t.duration_ms, 210000))/1000, 0, ut.loved_at IS NOT NULL, t.mbid, coalesce(ut.first_listen, 0)
			FROM listens l JOIN tracks t ON t.id=l.track_id
			LEFT JOIN user_tracks ut ON ut.user_id=l.user_id AND ut.track_id=t.id
			JOIN artists a ON a.id=t.artist_id
			WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? GROUP BY l.track_id ORDER BY c DESC, t.title LIMIT ? OFFSET ?`, nil
	}
	return "", fmt.Errorf("unknown kind %q", kind)
}

func (s *Store) top(ctx context.Context, userID int64, kind string, from, to int64, limit, offset int) ([]TopItem, error) {
	q, err := s.topQuery(kind)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, q, userID, from, to, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TopItem{}
	for rows.Next() {
		var it TopItem
		var firstListen int64
		if err := rows.Scan(&it.ID, &it.Name, &it.ArtistID, &it.Artist, &it.AlbumID, &it.Plays, &it.Seconds, &it.HasImage, &it.Loved, &it.MBID, &firstListen); err != nil {
			return nil, err
		}
		it.Rank = offset + len(out) + 1
		it.IsNew = firstListen >= from && firstListen < to
		out = append(out, it)
	}
	if kind == "tracks" && len(out) > 0 {
		ids := make([]int64, len(out))
		for i := range out {
			ids[i] = out[i].ID
		}
		cr := s.creditsFor(ctx, ids)
		for i := range out {
			if c := cr[out[i].ID]; len(c) > 1 {
				out[i].Artists = c
			}
		}
	}
	return out, rows.Err()
}

// Top returns the most played artists, albums or tracks in a range together
// with their rank in the previous range.
func (s *Store) Top(ctx context.Context, userID int64, kind string, r Range, limit, offset int) (*TopList, error) {
	items, err := s.top(ctx, userID, kind, r.From, r.To, limit, offset)
	if err != nil {
		return nil, err
	}
	tl := &TopList{Range: r, Kind: kind, Items: items}
	table, col := "listens", map[string]string{"artists": "artist_id", "albums": "album_id", "tracks": "track_id"}[kind]
	if kind == "artists" {
		table = "listen_artists"
	}
	s.db.QueryRowContext(ctx, `SELECT count(DISTINCT `+col+`) FROM `+table+` WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To).Scan(&tl.Total)
	if r.Period == "all" {
		for i := range tl.Items {
			tl.Items[i].IsNew = false
		}
	} else if len(items) > 0 {
		prev, err := s.top(ctx, userID, kind, r.PrevFrom, r.PrevTo, 1000, 0)
		if err == nil {
			ranks := make(map[int64]int, len(prev))
			for _, p := range prev {
				ranks[p.ID] = p.Rank
			}
			for i := range tl.Items {
				if rk, ok := ranks[tl.Items[i].ID]; ok {
					rk := rk
					tl.Items[i].PrevRank = &rk
				}
			}
		}
	}
	return tl, nil
}

// --- timeline & clock -------------------------------------------------------

type Bucket struct {
	Start   int64  `json:"start"`
	From    string `json:"from,omitempty"` // inclusive YYYY-MM-DD in user timezone
	To      string `json:"to,omitempty"`   // inclusive YYYY-MM-DD in user timezone
	Label   string `json:"label"`
	Listens int64  `json:"listens"`
}

func (s *Store) bucketStart(t time.Time, unit string) time.Time {
	switch unit {
	case "hour":
		return t.Truncate(time.Hour)
	case "day":
		return startOfDay(t)
	case "week":
		return startOfWeek(t)
	case "month":
		return time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, t.Location())
	default:
		return time.Date(t.Year(), 1, 1, 0, 0, 0, 0, t.Location())
	}
}

func nextBucket(t time.Time, unit string) time.Time {
	switch unit {
	case "hour":
		return t.Add(time.Hour)
	case "day":
		return t.AddDate(0, 0, 1)
	case "week":
		return t.AddDate(0, 0, 7)
	case "month":
		return t.AddDate(0, 1, 0)
	default:
		return t.AddDate(1, 0, 0)
	}
}

func bucketLabel(t time.Time, unit string) string {
	switch unit {
	case "hour":
		return t.Format("15")
	case "day":
		return t.Format("Mon 2 Jan")
	case "week":
		return t.Format("2 Jan 06")
	case "month":
		return t.Format("Jan 2006")
	default:
		return t.Format("2006")
	}
}

func bucketEndDate(t time.Time, unit string) time.Time {
	switch unit {
	case "hour", "day":
		return t
	case "week":
		return t.AddDate(0, 0, 6)
	case "month":
		return t.AddDate(0, 1, -1)
	default:
		return t.AddDate(1, 0, -1)
	}
}

// buckets builds empty, contiguous buckets covering r in loc.
func (s *Store) buckets(loc *time.Location, r Range, unit string) ([]Bucket, map[int64]int, error) {
	var out []Bucket
	idx := map[int64]int{}
	end := time.Unix(r.To, 0).In(loc)
	for t := s.bucketStart(time.Unix(r.From, 0).In(loc), unit); t.Before(end); t = nextBucket(t, unit) {
		if len(out) >= maxBuckets {
			return nil, nil, ErrRangeTooLarge
		}
		idx[t.Unix()] = len(out)
		out = append(out, Bucket{
			Start: t.Unix(),
			From:  t.Format("2006-01-02"),
			To:    bucketEndDate(t, unit).Format("2006-01-02"),
			Label: bucketLabel(t, unit),
		})
	}
	return out, idx, nil
}

type Timeline struct {
	Range   Range    `json:"range"`
	Unit    string   `json:"unit"`
	Buckets []Bucket `json:"buckets"`
}

// Timeline counts listens per bucket for userID. Optional filter restricts to
// one artist, album or track ("artist_id", id).
func (s *Store) Timeline(ctx context.Context, userID int64, r Range, unit, filterCol string, filterID int64) (*Timeline, error) {
	if unit == "" {
		unit = r.Bucket
	}
	loc := s.UserLocation(userID)
	bs, idx, err := s.buckets(loc, r, unit)
	if err != nil {
		return nil, err
	}
	q := `SELECT listened_at FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`
	args := []any{userID, r.From, r.To}
	switch filterCol {
	case "artist_id":
		q = `SELECT listened_at FROM listen_artists WHERE user_id=? AND artist_id=? AND listened_at>=? AND listened_at<?`
		args = []any{userID, filterID, r.From, r.To}
	case "album_id", "track_id":
		q += " AND " + filterCol + "=?"
		args = append(args, filterID)
	}
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts int64
	for rows.Next() {
		rows.Scan(&ts)
		b := s.bucketStart(time.Unix(ts, 0).In(loc), unit).Unix()
		if i, ok := idx[b]; ok {
			bs[i].Listens++
		}
	}
	return &Timeline{Range: r, Unit: unit, Buckets: bs}, rows.Err()
}

type Clock struct {
	Range Range      `json:"range"`
	Grid  [7][24]int `json:"grid"` // [weekday mon=0][hour]
	Max   int        `json:"max"`
}

func (s *Store) Clock(ctx context.Context, userID int64, r Range) (*Clock, error) {
	c := &Clock{Range: r}
	err := s.eachListenTime(ctx, userID, r.From, r.To, func(t time.Time) {
		wd := (int(t.Weekday()) + 6) % 7
		c.Grid[wd][t.Hour()]++
		if v := c.Grid[wd][t.Hour()]; v > c.Max {
			c.Max = v
		}
	})
	return c, err
}

// --- discoveries ------------------------------------------------------------

type Discovery struct {
	ID          int64  `json:"id"`
	Name        string `json:"name"`
	ArtistID    int64  `json:"artist_id,omitempty"`
	Artist      string `json:"artist,omitempty"`
	FirstListen int64  `json:"first_listen"`
	Plays       int64  `json:"plays"`       // in range
	TotalPlays  int64  `json:"total_plays"` // all time
	HasImage    bool   `json:"has_image"`
	FirstTrack  string `json:"first_track,omitempty"`
	GapDays     int64  `json:"gap_days,omitempty"` // for comebacks
}

type Discoveries struct {
	Range          Range       `json:"range"`
	NewArtists     []Discovery `json:"new_artists"`
	NewAlbums      []Discovery `json:"new_albums"`
	NewTracks      []Discovery `json:"new_tracks"`
	Comebacks      []Discovery `json:"comebacks"`
	CountArtists   int64       `json:"count_artists"`
	CountAlbums    int64       `json:"count_albums"`
	CountTracks    int64       `json:"count_tracks"`
	NewListens     int64       `json:"new_artist_listens"` // listens of newly discovered artists
	TotalListens   int64       `json:"total_listens"`
	DiscoveryRate  float64     `json:"discovery_rate"` // share of listens going to new artists
	Timeline       []Bucket    `json:"timeline"`       // new artists per bucket
	TimelineTracks []Bucket    `json:"timeline_tracks"`
	Stickiness     float64     `json:"stickiness"` // share of new artists listened to again after the range
}

func (s *Store) Discoveries(ctx context.Context, userID int64, r Range, limit int) (*Discoveries, error) {
	d := &Discoveries{Range: r}
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.name, ua.first_listen, ua.plays, a.image IS NOT NULL,
		(SELECT count(*) FROM listen_artists la WHERE la.user_id=?1 AND la.artist_id=a.id AND la.listened_at>=?2 AND la.listened_at<?3) p,
		(SELECT t.title FROM listen_artists la JOIN listens l ON l.id=la.listen_id JOIN tracks t ON t.id=l.track_id WHERE la.user_id=?1 AND la.artist_id=a.id ORDER BY la.listened_at LIMIT 1)
		FROM user_artists ua JOIN artists a ON a.id=ua.artist_id
		WHERE ua.user_id=?1 AND ua.first_listen>=?2 AND ua.first_listen<?3 ORDER BY p DESC, ua.first_listen LIMIT ?4`, userID, r.From, r.To, limit)
	if err != nil {
		return nil, err
	}
	d.NewArtists = []Discovery{}
	for rows.Next() {
		var x Discovery
		rows.Scan(&x.ID, &x.Name, &x.FirstListen, &x.TotalPlays, &x.HasImage, &x.Plays, &x.FirstTrack)
		d.NewArtists = append(d.NewArtists, x)
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, ua.first_listen, ua.plays, al.image IS NOT NULL,
		(SELECT count(*) FROM listens l WHERE l.user_id=?1 AND l.album_id=al.id AND l.listened_at>=?2 AND l.listened_at<?3) p
		FROM user_albums ua JOIN albums al ON al.id=ua.album_id JOIN artists ar ON ar.id=al.artist_id
		WHERE ua.user_id=?1 AND ua.first_listen>=?2 AND ua.first_listen<?3 ORDER BY p DESC LIMIT ?4`, userID, r.From, r.To, limit)
	if err != nil {
		return nil, err
	}
	d.NewAlbums = []Discovery{}
	for rows.Next() {
		var x Discovery
		rows.Scan(&x.ID, &x.Name, &x.ArtistID, &x.Artist, &x.FirstListen, &x.TotalPlays, &x.HasImage, &x.Plays)
		d.NewAlbums = append(d.NewAlbums, x)
	}
	rows.Close()

	rows, err = s.db.QueryContext(ctx, `SELECT t.id, t.title, ar.id, t.credit, ut.first_listen, ut.plays,
		(SELECT count(*) FROM listens l WHERE l.user_id=?1 AND l.track_id=t.id AND l.listened_at>=?2 AND l.listened_at<?3) p
		FROM user_tracks ut JOIN tracks t ON t.id=ut.track_id JOIN artists ar ON ar.id=t.artist_id
		WHERE ut.user_id=?1 AND ut.first_listen>=?2 AND ut.first_listen<?3 ORDER BY p DESC LIMIT ?4`, userID, r.From, r.To, limit)
	if err != nil {
		return nil, err
	}
	d.NewTracks = []Discovery{}
	for rows.Next() {
		var x Discovery
		rows.Scan(&x.ID, &x.Name, &x.ArtistID, &x.Artist, &x.FirstListen, &x.TotalPlays, &x.Plays)
		d.NewTracks = append(d.NewTracks, x)
	}
	rows.Close()

	// Comebacks: artists played in range that had a pause of at least 180
	// days right before their first listen in this range.
	rows, err = s.db.QueryContext(ctx, `WITH inr AS (
			SELECT artist_id, min(listened_at) first_in, count(*) p FROM listen_artists WHERE user_id=?1 AND listened_at>=?2 AND listened_at<?3 GROUP BY artist_id
		)
		SELECT a.id, a.name, ua.plays, a.image IS NOT NULL, inr.p, inr.first_in,
			(SELECT max(listened_at) FROM listen_artists l WHERE l.user_id=?1 AND l.artist_id=inr.artist_id AND l.listened_at<?2) prev
		FROM inr JOIN artists a ON a.id=inr.artist_id JOIN user_artists ua ON ua.user_id=?1 AND ua.artist_id=inr.artist_id
		WHERE ua.first_listen < ?2 AND prev IS NOT NULL AND inr.first_in - prev >= 180*86400
		ORDER BY inr.p DESC LIMIT ?4`, userID, r.From, r.To, limit)
	if err != nil {
		return nil, err
	}
	d.Comebacks = []Discovery{}
	for rows.Next() {
		var x Discovery
		var prev int64
		rows.Scan(&x.ID, &x.Name, &x.TotalPlays, &x.HasImage, &x.Plays, &x.FirstListen, &prev)
		x.GapDays = (x.FirstListen - prev) / 86400
		d.Comebacks = append(d.Comebacks, x)
	}
	rows.Close()

	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_artists WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, r.From, r.To).Scan(&d.CountArtists)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_albums WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, r.From, r.To).Scan(&d.CountAlbums)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_tracks WHERE user_id=? AND first_listen>=? AND first_listen<?`, userID, r.From, r.To).Scan(&d.CountTracks)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To).Scan(&d.TotalListens)
	s.db.QueryRowContext(ctx, `SELECT count(DISTINCT la.listen_id) FROM listen_artists la JOIN user_artists ua ON ua.user_id=la.user_id AND ua.artist_id=la.artist_id
		WHERE la.user_id=? AND la.listened_at>=? AND la.listened_at<? AND ua.first_listen>=? AND ua.first_listen<?`, userID, r.From, r.To, r.From, r.To).Scan(&d.NewListens)
	if d.TotalListens > 0 {
		d.DiscoveryRate = float64(d.NewListens) / float64(d.TotalListens)
	}
	if d.CountArtists > 0 && r.To < time.Now().Unix() {
		var kept int64
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_artists WHERE user_id=? AND first_listen>=? AND first_listen<? AND last_listen>=?`, userID, r.From, r.To, r.To).Scan(&kept)
		d.Stickiness = float64(kept) / float64(d.CountArtists)
	}

	// Discovery timeline
	unit := r.Bucket
	if unit == "hour" {
		unit = "day"
	}
	loc := s.UserLocation(userID)
	bs, idx, err := s.buckets(loc, r, unit)
	if err != nil {
		return nil, err
	}
	bt, idxT, err := s.buckets(loc, r, unit)
	if err != nil {
		return nil, err
	}
	fill := func(q string, b []Bucket, ix map[int64]int) {
		rows, err := s.db.QueryContext(ctx, q, userID, r.From, r.To)
		if err != nil {
			return
		}
		defer rows.Close()
		var ts int64
		for rows.Next() {
			rows.Scan(&ts)
			k := s.bucketStart(time.Unix(ts, 0).In(loc), unit).Unix()
			if i, ok := ix[k]; ok {
				b[i].Listens++
			}
		}
	}
	fill(`SELECT first_listen FROM user_artists WHERE user_id=? AND first_listen>=? AND first_listen<?`, bs, idx)
	fill(`SELECT first_listen FROM user_tracks WHERE user_id=? AND first_listen>=? AND first_listen<?`, bt, idxT)
	d.Timeline, d.TimelineTracks = bs, bt
	return d, nil
}

// EntityStats are per artist/album/track figures shown on detail pages.
type EntityStats struct {
	Plays       int64   `json:"plays,omitempty"`
	Rank        int     `json:"rank"` // rank among its kind
	Share       float64 `json:"share"`
	Seconds     int64   `json:"seconds,omitempty"`
	ThisYear    int64   `json:"this_year"`
	ThisMonth   int64   `json:"this_month"`
	FirstListen *int64  `json:"first_listen,omitempty"`
	LastListen  *int64  `json:"last_listen,omitempty"`
	PeakMonth   string  `json:"peak_month,omitempty"`
	PeakPlays   int64   `json:"peak_plays"`
}

func (s *Store) EntityStats(ctx context.Context, userID int64, col string, id int64) (*EntityStats, error) {
	table := map[string]string{"artist_id": "user_artists", "album_id": "user_albums", "track_id": "user_tracks"}[col]
	if table == "" {
		return nil, fmt.Errorf("bad column")
	}
	es := &EntityStats{}
	src := "listens"
	if col == "artist_id" {
		src = "listen_artists" // includes featured appearances
	}
	var plays, total int64
	s.db.QueryRowContext(ctx, `SELECT plays FROM `+table+` WHERE user_id=? AND `+col+`=?`, userID, id).Scan(&plays)
	if plays > 0 {
		s.db.QueryRowContext(ctx, `SELECT count(*)+1 FROM `+table+` WHERE user_id=? AND plays>?`, userID, plays).Scan(&es.Rank)
	}
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=?`, userID).Scan(&total)
	if total > 0 {
		es.Share = float64(plays) / float64(total)
	}
	loc := s.UserLocation(userID)
	now := time.Now().In(loc)
	y := time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc).Unix()
	m := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, loc).Unix()
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+src+` WHERE user_id=? AND `+col+`=? AND listened_at>=?`, userID, id, y).Scan(&es.ThisYear)
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM `+src+` WHERE user_id=? AND `+col+`=? AND listened_at>=?`, userID, id, m).Scan(&es.ThisMonth)
	months := map[string]int64{}
	rows, err := s.db.QueryContext(ctx, `SELECT listened_at FROM `+src+` WHERE user_id=? AND `+col+`=?`, userID, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts int64
	for rows.Next() {
		rows.Scan(&ts)
		k := time.Unix(ts, 0).In(loc).Format("2006-01")
		months[k]++
		if months[k] > es.PeakPlays || (months[k] == es.PeakPlays && k < es.PeakMonth) {
			es.PeakPlays, es.PeakMonth = months[k], k
		}
	}
	return es, nil
}

// EntityRange is used by the all-time timeline of detail pages.
func (s *Store) EntityRange(userID int64, col string, id int64) (Range, error) {
	loc := s.UserLocation(userID)
	table := map[string]string{"artist_id": "user_artists", "album_id": "user_albums", "track_id": "user_tracks"}[col]
	if table == "" {
		return Range{}, fmt.Errorf("bad column")
	}
	var first, last sql.NullInt64
	s.db.QueryRow(`SELECT first_listen, last_listen FROM `+table+` WHERE user_id=? AND `+col+`=?`, userID, id).Scan(&first, &last)
	if !first.Valid {
		return Range{}, ErrNotFound
	}
	ft := time.Unix(first.Int64, 0).In(loc)
	start := time.Date(ft.Year(), ft.Month(), 1, 0, 0, 0, 0, loc)
	end := startOfDay(time.Now().In(loc)).AddDate(0, 0, 1)
	r := Range{Period: "all", From: start.Unix(), To: end.Unix(), Bucket: "month"}
	if end.Sub(start) > 8*365*24*time.Hour {
		r.Bucket = "year"
	} else if end.Sub(start) < 120*24*time.Hour {
		r.Bucket = "week"
	}
	return r, nil
}
