package store

import (
	"context"
	"database/sql"
	"time"
)

type MonthlyTop struct {
	Month       string `json:"month"` // YYYY-MM
	Label       string `json:"label"` // Jan, Feb, ...
	Plays       int64  `json:"plays"` // total listens in month
	ArtistID    int64  `json:"artist_id,omitempty"`
	Artist      string `json:"artist,omitempty"`
	ArtistPlays int64  `json:"artist_plays,omitempty"`
	HasImage    bool   `json:"has_image,omitempty"`
}

type RepeatDay struct {
	Date     string `json:"date"`
	TrackID  int64  `json:"track_id"`
	Title    string `json:"title"`
	ArtistID int64  `json:"artist_id"`
	Artist   string `json:"artist"`
	AlbumID  int64  `json:"album_id,omitempty"`
	Album    string `json:"album,omitempty"`
	Plays    int64  `json:"plays"`
}

type ReportHighlights struct {
	TopArtistShare float64      `json:"top_artist_share"`
	Top10Share     float64      `json:"top10_share"`
	DayPart        string       `json:"day_part"`
	DayPartShare   float64      `json:"day_part_share"`
	WeekendShare   float64      `json:"weekend_share"`
	ExplorerStyle  string       `json:"explorer_style"`
	RepeatDay      *RepeatDay   `json:"repeat_day,omitempty"`
	MonthlyTop     []MonthlyTop `json:"monthly_top"`
	Milestones     []Milestone  `json:"milestones"`
}

type Report struct {
	Range       Range            `json:"range"`
	Overview    *Overview        `json:"overview"`
	Artists     []TopItem        `json:"artists"`
	Albums      []TopItem        `json:"albums"`
	Tracks      []TopItem        `json:"tracks"`
	Timeline    *Timeline        `json:"timeline"`
	Clock       *Clock           `json:"clock"`
	Discoveries *Discoveries     `json:"discoveries"`
	Insights    *Insights        `json:"insights"`
	Highlights  ReportHighlights `json:"highlights"`
}

// Report assembles a full listening report (week, month, or year) for userID.
func (s *Store) Report(ctx context.Context, userID int64, r Range) (*Report, error) {
	ov, err := s.Overview(ctx, userID, r)
	if err != nil {
		return nil, err
	}
	artists, err := s.Top(ctx, userID, "artists", r, 10, 0)
	if err != nil {
		return nil, err
	}
	albums, err := s.Top(ctx, userID, "albums", r, 16, 0)
	if err != nil {
		return nil, err
	}
	tracks, err := s.Top(ctx, userID, "tracks", r, 10, 0)
	if err != nil {
		return nil, err
	}
	tl, err := s.Timeline(ctx, userID, r, "", "", 0)
	if err != nil {
		return nil, err
	}
	clk, err := s.Clock(ctx, userID, r)
	if err != nil {
		return nil, err
	}
	disc, err := s.Discoveries(ctx, userID, r, 8)
	if err != nil {
		return nil, err
	}
	ins, err := s.Insights(ctx, userID, r)
	if err != nil {
		return nil, err
	}

	hl := ReportHighlights{
		MonthlyTop: []MonthlyTop{},
		Milestones: []Milestone{},
	}

	totalListens := ov.Current.Listens
	if totalListens > 0 {
		if len(artists.Items) > 0 {
			hl.TopArtistShare = min(1, float64(artists.Items[0].Plays)/float64(totalListens))
			var top10 int64
			for _, it := range artists.Items {
				top10 += it.Plays
			}
			hl.Top10Share = min(1, float64(top10)/float64(totalListens))
		}

		// Day part & weekend share from Clock grid (0=Mon .. 6=Sun).
		var morning, afternoon, evening, night, weekend, gridTotal int
		for wd := 0; wd < 7; wd++ {
			for hr := 0; hr < 24; hr++ {
				n := clk.Grid[wd][hr]
				if n == 0 {
					continue
				}
				gridTotal += n
				if wd >= 5 {
					weekend += n
				}
				switch {
				case hr >= 5 && hr < 12:
					morning += n
				case hr >= 12 && hr < 18:
					afternoon += n
				case hr >= 18 && hr < 23:
					evening += n
				default:
					night += n
				}
			}
		}
		if gridTotal > 0 {
			hl.WeekendShare = float64(weekend) / float64(gridTotal)
			parts := []struct {
				name string
				n    int
			}{
				{"Early bird", morning},
				{"Daytime listener", afternoon},
				{"Evening listener", evening},
				{"Night owl", night},
			}
			best := parts[0]
			for _, p := range parts[1:] {
				if p.n > best.n {
					best = p
				}
			}
			hl.DayPart = best.name
			hl.DayPartShare = float64(best.n) / float64(gridTotal)
		}

		switch {
		case disc.DiscoveryRate >= 0.30:
			hl.ExplorerStyle = "Explorer"
		case disc.DiscoveryRate >= 0.12:
			hl.ExplorerStyle = "Balanced"
		default:
			hl.ExplorerStyle = "Loyalist"
		}

		// Peak single-day track repeat.
		if rd, err := s.repeatDay(ctx, userID, r); err == nil && rd != nil {
			hl.RepeatDay = rd
		}
	}

	// Milestones reached during this report window.
	if ms, err := s.Milestones(ctx, userID); err == nil {
		for _, m := range ms.Items {
			if m.Listen.ListenedAt >= r.From && m.Listen.ListenedAt < r.To {
				hl.Milestones = append(hl.Milestones, m)
			}
		}
	}

	// Year report: artist of the month breakdown.
	if r.Period == "year" {
		if mt, err := s.monthlyTopArtists(ctx, userID, r); err == nil {
			hl.MonthlyTop = mt
		}
	}

	return &Report{
		Range:       r,
		Overview:    ov,
		Artists:     artists.Items,
		Albums:      albums.Items,
		Tracks:      tracks.Items,
		Timeline:    tl,
		Clock:       clk,
		Discoveries: disc,
		Insights:    ins,
		Highlights:  hl,
	}, nil
}

func (s *Store) repeatDay(ctx context.Context, userID int64, r Range) (*RepeatDay, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT listened_at, track_id, coalesce(album_id, 0) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	loc := s.UserLocation(userID)
	type key struct {
		day     string
		trackID int64
	}
	counts := map[key]int64{}
	albums := map[key]int64{}
	var bestKey key
	var bestCount int64
	for rows.Next() {
		var ts, tid, aid int64
		if err := rows.Scan(&ts, &tid, &aid); err != nil {
			return nil, err
		}
		k := key{day: time.Unix(ts, 0).In(loc).Format("2006-01-02"), trackID: tid}
		if aid > 0 && albums[k] == 0 {
			albums[k] = aid
		}
		c := counts[k] + 1
		counts[k] = c
		if c > bestCount || (c == bestCount && k.day > bestKey.day) {
			bestCount = c
			bestKey = k
		}
	}
	if bestCount < 2 {
		return nil, nil
	}
	rd := &RepeatDay{Date: bestKey.day, TrackID: bestKey.trackID, Plays: bestCount}
	err = s.db.QueryRowContext(ctx, `SELECT tr.title, tr.artist_id, a.name
		FROM tracks tr JOIN artists a ON a.id=tr.artist_id
		WHERE tr.id=?`, bestKey.trackID).Scan(&rd.Title, &rd.ArtistID, &rd.Artist)
	if err != nil {
		return nil, err
	}
	if alID := albums[bestKey]; alID > 0 {
		rd.AlbumID = alID
		var alTitle sql.NullString
		if s.db.QueryRowContext(ctx, `SELECT title FROM albums WHERE id=?`, alID).Scan(&alTitle) == nil && alTitle.Valid {
			rd.Album = alTitle.String
		}
	}
	return rd, nil
}

func (s *Store) monthlyTopArtists(ctx context.Context, userID int64, r Range) ([]MonthlyTop, error) {
	loc := s.UserLocation(userID)
	year := time.Unix(r.From, 0).In(loc).Year()
	now := time.Now().In(loc)
	out := make([]MonthlyTop, 0, 12)
	for m := time.January; m <= time.December; m++ {
		mStart := time.Date(year, m, 1, 0, 0, 0, 0, loc)
		if mStart.After(now) {
			break
		}
		mEnd := mStart.AddDate(0, 1, 0)
		mt := MonthlyTop{
			Month: mStart.Format("2006-01"),
			Label: mStart.Format("Jan"),
		}
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`,
			userID, mStart.Unix(), mEnd.Unix()).Scan(&mt.Plays)
		if mt.Plays > 0 {
			var aid, aplays int64
			var aname string
			var hasImg bool
			err := s.db.QueryRowContext(ctx, `SELECT a.id, a.name, count(*) c, a.image IS NOT NULL
				FROM listen_artists la JOIN artists a ON a.id=la.artist_id
				WHERE la.user_id=? AND la.listened_at>=? AND la.listened_at<?
				GROUP BY a.id ORDER BY c DESC, a.name ASC LIMIT 1`,
				userID, mStart.Unix(), mEnd.Unix()).Scan(&aid, &aname, &aplays, &hasImg)
			if err == nil {
				mt.ArtistID = aid
				mt.Artist = aname
				mt.ArtistPlays = aplays
				mt.HasImage = hasImg
			}
		}
		out = append(out, mt)
	}
	return out, nil
}
