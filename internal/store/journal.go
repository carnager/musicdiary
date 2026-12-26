package store

import (
	"context"
	"database/sql"
)

type DayName struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Listens int64  `json:"listens"`
}

// ListeningDay sums up the listens between two times.
type ListeningDay struct {
	Listens     int64     `json:"listens"`
	ArtistCount int       `json:"artist_count"`
	Artists     []DayName `json:"artists"` // the most played
	Albums      []DayName `json:"albums"`
}

const dayNames = 5

// NextListen returns the time of the newest listen in [from, to), or of the
// oldest when ascending. It is 0 when there is none.
func (s *Store) NextListen(ctx context.Context, userID, from, to int64, ascending bool) (int64, error) {
	edge := "max"
	if ascending {
		edge = "min"
	}
	var at sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT `+edge+`(listened_at) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, from, to).Scan(&at)
	return at.Int64, err
}

func (s *Store) ListeningDay(ctx context.Context, userID, from, to int64) (ListeningDay, error) {
	var day ListeningDay
	names := func(query string) ([]DayName, error) {
		rows, err := s.db.QueryContext(ctx, query, userID, from, to)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		list := []DayName{}
		for rows.Next() {
			var n DayName
			if err := rows.Scan(&n.ID, &n.Name, &n.Listens); err != nil {
				return nil, err
			}
			list = append(list, n)
		}
		return list, rows.Err()
	}
	var err error
	day.Artists, err = names(`SELECT a.id, a.name, count(*) FROM listens l JOIN artists a ON a.id=l.artist_id
		WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? GROUP BY a.id ORDER BY 3 DESC, a.name`)
	if err != nil {
		return day, err
	}
	day.ArtistCount = len(day.Artists)
	for _, a := range day.Artists {
		day.Listens += a.Listens
	}
	day.Artists = day.Artists[:min(dayNames, len(day.Artists))]
	day.Albums, err = names(`SELECT al.id, al.title, count(*) FROM listens l JOIN albums al ON al.id=l.album_id
		WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? GROUP BY al.id ORDER BY 3 DESC, al.title`)
	day.Albums = day.Albums[:min(dayNames, len(day.Albums))]
	return day, err
}
