package store

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
)

// ListenEdit changes one listen. Unset fields stay as they are; an empty album
// removes the listen from its album.
type ListenEdit struct {
	ID         int64   `json:"id"`
	ListenedAt int64   `json:"listened_at,omitempty"`
	Artist     *string `json:"artist,omitempty"`
	Track      *string `json:"track,omitempty"`
	Album      *string `json:"album,omitempty"`
}

var (
	ErrBadListenTime  = errors.New("choose a date and time that is not in the future")
	ErrBadListenName  = errors.New("artist and track cannot be empty")
	ErrListenConflict = errors.New("this track already has a listen at that time")
)

type listenRow struct {
	id, at, track, artist int64
	album                 sql.NullInt64
	client, source, extra sql.NullString
	credit, title, record string // artist credit, track title and album title
}

// loadListens reads the user's listens, latest first. The relay looks them up
// in this order. Unknown ids are left out.
func loadListens(tx *sql.Tx, userID int64, ids []int64) ([]listenRow, error) {
	rows := make([]listenRow, 0, len(ids))
	for _, id := range ids {
		var r listenRow
		err := tx.QueryRow(`SELECT l.id,l.listened_at,l.track_id,l.artist_id,l.album_id,l.client,l.source,l.extra,t.credit,t.title,coalesce(al.title,'')
			FROM listens l JOIN tracks t ON t.id=l.track_id LEFT JOIN albums al ON al.id=l.album_id WHERE l.id=? AND l.user_id=?`, id, userID).
			Scan(&r.id, &r.at, &r.track, &r.artist, &r.album, &r.client, &r.source, &r.extra, &r.credit, &r.title, &r.record)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}
		rows = append(rows, r)
	}
	slices.SortFunc(rows, func(a, b listenRow) int { return cmp.Compare(b.at, a.at) })
	return rows, nil
}

// rename points the listen at the edited artist, track and album.
func (r *listenRow) rename(tx *sql.Tx, res *Resolver, e ListenEdit) error {
	in := ListenInput{ListenedAt: r.at, Artist: r.credit, Track: r.title, Album: r.record}
	for _, f := range []struct {
		from *string
		to   *string
	}{{e.Artist, &in.Artist}, {e.Track, &in.Track}, {e.Album, &in.Album}} {
		if f.from != nil {
			*f.to = strings.TrimSpace(*f.from)
		}
	}
	if in.Artist == "" || in.Track == "" {
		return ErrBadListenName
	}
	var err error
	if Key(in.Artist) == Key(r.credit) && Key(in.Track) == Key(r.title) {
		// Same track: keep its artist, which may be known under another spelling.
		if Key(in.Album) == Key(r.record) {
			return nil
		}
		var album int64
		if album, err = res.Album(r.artist, in.Album, "", ""); err == nil {
			r.album = sql.NullInt64{Int64: album, Valid: album > 0}
			r.record = in.Album
		}
		return err
	}
	artist, album, track, err := res.Resolve(&in)
	if err != nil {
		return err
	}
	r.artist, r.track, r.album = artist, track, sql.NullInt64{Int64: album, Valid: album > 0}
	r.credit, r.title, r.record = in.Artist, in.Track, in.Album
	// Links and ids of the client describe the track it reported.
	if r.extra.Valid {
		return tx.QueryRow(`SELECT nullif(json_remove(?,'$.origin_url','$.spotify_id','$.isrc','$.tracknumber'),'{}')`, r.extra.String).Scan(&r.extra)
	}
	return nil
}

// EditListens changes several listens in one transaction and returns how many
// are different now. Either all edits apply or none do. It returns ErrNotFound
// for an unknown listen.
//
// The play counts and first/last dates are kept by insert and delete triggers.
// Taking all rows out before putting them back also lets listens of one track
// swap or shift times without colliding with each other.
func (s *Store) EditListens(ctx context.Context, userID int64, edits []ListenEdit) (changed int, err error) {
	latest := time.Now().Unix() + 300
	byID := make(map[int64]ListenEdit, len(edits))
	var ids []int64
	for _, e := range edits {
		keep := e.ListenedAt == 0 && (e.Artist != nil || e.Track != nil || e.Album != nil)
		if !keep && (e.ListenedAt < 1 || e.ListenedAt > latest) {
			return 0, ErrBadListenTime
		}
		if _, ok := byID[e.ID]; !ok {
			ids = append(ids, e.ID)
		}
		byID[e.ID] = e
	}
	err = s.Write(ctx, func(tx *sql.Tx) error {
		res := NewResolver(tx)
		var before, after []listenRow
		rows, err := loadListens(tx, userID, ids)
		if err != nil {
			return err
		}
		if len(rows) < len(ids) {
			return ErrNotFound
		}
		for _, old := range rows {
			r, e := old, byID[old.id]
			if e.ListenedAt > 0 {
				r.at = e.ListenedAt
			}
			if e.Artist != nil || e.Track != nil || e.Album != nil {
				if err := r.rename(tx, res, e); err != nil {
					return err
				}
			}
			if r != old {
				before, after = append(before, old), append(after, r)
			}
		}
		for _, r := range before {
			if _, err := tx.Exec(`DELETE FROM listens WHERE id=?`, r.id); err != nil {
				return err
			}
		}
		for i, r := range after {
			res, err := tx.Exec(`INSERT INTO listens(id,user_id,listened_at,track_id,artist_id,album_id,client,source,extra)
				VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(user_id,listened_at,track_id) DO NOTHING`,
				r.id, userID, r.at, r.track, r.artist, r.album, r.client, r.source, r.extra)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return ErrListenConflict
			}
			if err := queueRelayEdit(tx, userID, before[i], &r); err != nil {
				return err
			}
		}
		for i, r := range after {
			if r.track == before[i].track {
				continue
			}
			if err := moveLove(tx, userID, before[i].track, r.track); err != nil {
				return err
			}
		}
		changed = len(after)
		return nil
	})
	return changed, err
}

// moveLove passes the heart on when the last listen of a track is corrected to
// another track.
func moveLove(tx *sql.Tx, userID, from, to int64) error {
	var at sql.NullInt64
	err := tx.QueryRow(`SELECT loved_at FROM user_tracks WHERE user_id=? AND track_id=? AND plays<=0`, userID, from).Scan(&at)
	if errors.Is(err, sql.ErrNoRows) || err == nil && !at.Valid {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO user_tracks(user_id,track_id,loved_at) VALUES(?,?,?)
		ON CONFLICT(user_id,track_id) DO UPDATE SET loved_at=coalesce(loved_at,excluded.loved_at)`, userID, to, at.Int64); err != nil {
		return err
	}
	_, err = tx.Exec(`DELETE FROM user_tracks WHERE user_id=? AND track_id=?`, userID, from)
	return err
}

// DeleteListens removes several listens and returns how many existed.
func (s *Store) DeleteListens(ctx context.Context, userID int64, ids []int64) (total int64, err error) {
	err = s.Write(ctx, func(tx *sql.Tx) error {
		total, err = deleteListens(tx, userID, ids)
		return err
	})
	return total, err
}

func deleteListens(tx *sql.Tx, userID int64, ids []int64) (total int64, err error) {
	rows, err := loadListens(tx, userID, ids)
	if err != nil {
		return 0, err
	}
	for _, r := range rows {
		if _, err := tx.Exec(`DELETE FROM listens WHERE id=?`, r.id); err != nil {
			return total, err
		}
		if err := queueRelayEdit(tx, userID, r, nil); err != nil {
			return total, err
		}
		total++
	}
	return total, nil
}
