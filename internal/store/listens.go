package store

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

// ListenInput is a single listen as delivered by a client or importer.
type ListenInput struct {
	ListenedAt       int64           `json:"listened_at"`
	Artist           string          `json:"artist"`
	Track            string          `json:"track"`
	Album            string          `json:"album,omitempty"`
	ArtistMBID       string          `json:"artist_mbid,omitempty"`
	ReleaseMBID      string          `json:"release_mbid,omitempty"`
	ReleaseGroupMBID string          `json:"release_group_mbid,omitempty"`
	RecordingMBID    string          `json:"recording_mbid,omitempty"`
	DurationMs       int64           `json:"duration_ms,omitempty"`
	MSID             string          `json:"-"`                 // ListenBrainz recording_msid, if known
	Refs             []string        `json:"-"`                 // further external ids (e.g. mapped recording mbids)
	Credits          []Credit        `json:"credits,omitempty"` // exact artist credits, if known
	ArtistMBIDs      []string        `json:"-"`                 // all artist mbids, in credit order
	Client           string          `json:"client,omitempty"`
	Source           string          `json:"-"`
	Extra            json.RawMessage `json:"-"`
}

func (in *ListenInput) Clean() error {
	in.Artist = strings.TrimSpace(in.Artist)
	in.Track = strings.TrimSpace(in.Track)
	in.Album = strings.TrimSpace(in.Album)
	if in.Artist == "" || in.Track == "" {
		return errors.New("artist and track are required")
	}
	if in.ListenedAt <= 0 {
		in.ListenedAt = time.Now().Unix()
	}
	in.ArtistMBID = firstMBID(in.ArtistMBID)
	in.ReleaseMBID = firstMBID(in.ReleaseMBID)
	in.ReleaseGroupMBID = firstMBID(in.ReleaseGroupMBID)
	in.RecordingMBID = firstMBID(in.RecordingMBID)
	return nil
}

// IsValidMBID reports whether s is a canonical 36-character UUID.
func IsValidMBID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < 36; i++ {
		c := s[i]
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func firstMBID(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, ",; "); i >= 0 {
		s = s[:i]
	}
	if !IsValidMBID(s) {
		return ""
	}
	return strings.ToLower(s)
}

// MSID derives a stable pseudo MessyBrainz id for a track so ListenBrainz
// clients can reference tracks that have no MusicBrainz recording id.
func MSID(artistKey, titleKey string) string {
	ns := []byte{0x6b, 0xa7, 0xb8, 0x10, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	h := sha1.New()
	h.Write(ns)
	h.Write([]byte("musicdiary:" + artistKey + "\x00" + titleKey))
	b := h.Sum(nil)[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// Resolver maps names to entity ids inside one write transaction, caching
// lookups so that bulk imports stay fast.
type Resolver struct {
	tx      *sql.Tx
	artists map[string]int64
	albums  map[string]int64
	tracks  map[string]int64
}

func NewResolver(tx *sql.Tx) *Resolver {
	return &Resolver{tx: tx, artists: map[string]int64{}, albums: map[string]int64{}, tracks: map[string]int64{}}
}

func (r *Resolver) Artist(name, mbid string) (int64, error) {
	k := Key(name)
	if id, ok := r.artists[k]; ok {
		return id, nil
	}
	var id int64
	err := r.tx.QueryRow(`SELECT id FROM artists WHERE name_key=?`, k).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) && mbid != "" {
		// same artist under another spelling ("Janelle Monae" / "Janelle Monáe")
		err = r.tx.QueryRow(`SELECT id FROM artists WHERE mbid=? ORDER BY plays DESC LIMIT 1`, mbid).Scan(&id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		err = r.tx.QueryRow(`INSERT INTO artists(name,name_key,mbid) VALUES(?,?,?) RETURNING id`, name, k, nullStr(mbid)).Scan(&id)
	} else if err == nil && mbid != "" {
		_, err = r.tx.Exec(`UPDATE artists SET mbid=? WHERE id=? AND mbid IS NULL`, mbid, id)
	}
	if err != nil {
		return 0, err
	}
	r.artists[k] = id
	return id, nil
}

func (r *Resolver) Album(artistID int64, title, mbid, rgMBID string) (int64, error) {
	if title == "" {
		return 0, nil
	}
	k := fmt.Sprintf("%d\x00%s", artistID, Key(title))
	if id, ok := r.albums[k]; ok {
		return id, nil
	}
	var id int64
	err := r.tx.QueryRow(`SELECT id FROM albums WHERE artist_id=? AND title_key=?`, artistID, Key(title)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = r.tx.QueryRow(`INSERT INTO albums(artist_id,title,title_key,mbid,rg_mbid) VALUES(?,?,?,?,?) RETURNING id`,
			artistID, title, Key(title), nullStr(mbid), nullStr(rgMBID)).Scan(&id)
	} else if err == nil && (mbid != "" || rgMBID != "") {
		_, err = r.tx.Exec(`UPDATE albums SET mbid=coalesce(mbid,?), rg_mbid=coalesce(rg_mbid,?) WHERE id=?`, nullStr(mbid), nullStr(rgMBID), id)
	}
	if err != nil {
		return 0, err
	}
	r.albums[k] = id
	return id, nil
}

func (r *Resolver) Track(credits []Credit, artistIDs []int64, shown int, credit, title, mbid string, durationMs int64) (int64, error) {
	ck := Key(credit)
	k := ck + "\x00" + Key(title)
	if id, ok := r.tracks[k]; ok {
		return id, nil
	}
	var id int64
	err := r.tx.QueryRow(`SELECT id FROM tracks WHERE credit_key=? AND title_key=?`, ck, Key(title)).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		err = r.tx.QueryRow(`INSERT INTO tracks(artist_id,credit,credit_key,title,title_key,mbid,msid,duration_ms) VALUES(?,?,?,?,?,?,?,?) RETURNING id`,
			artistIDs[0], credit, ck, title, Key(title), nullStr(mbid), MSID(ck, Key(title)), nullInt(durationMs)).Scan(&id)
		for i, aid := range artistIDs {
			if err != nil {
				break
			}
			show := 0
			if i < shown {
				show = 1
			}
			_, err = r.tx.Exec(`INSERT OR IGNORE INTO track_artists(track_id,artist_id,position,join_phrase,shown) VALUES(?,?,?,?,?)`, id, aid, i, credits[i].Join, show)
		}
	} else if err == nil && (mbid != "" || durationMs > 0) {
		_, err = r.tx.Exec(`UPDATE tracks SET mbid=coalesce(mbid,?), duration_ms=coalesce(duration_ms,?) WHERE id=?`, nullStr(mbid), nullInt(durationMs), id)
	}
	if err != nil {
		return 0, err
	}
	r.tracks[k] = id
	return id, nil
}

// Resolve returns artist, album and track ids for a listen.
// The returned artist is the primary (first credited) artist.
func (r *Resolver) Resolve(in *ListenInput) (artistID, albumID, trackID int64, err error) {
	credits, shown := r.credits(in)
	ids := make([]int64, 0, len(credits))
	seen := map[int64]bool{}
	var kept []Credit
	for i, c := range credits {
		id, err := r.Artist(c.Name, c.MBID)
		if err != nil {
			return 0, 0, 0, err
		}
		if seen[id] {
			if i < shown {
				shown--
			}
			continue
		}
		seen[id] = true
		ids = append(ids, id)
		kept = append(kept, c)
	}
	artistID = ids[0]
	if albumID, err = r.Album(artistID, in.Album, in.ReleaseMBID, in.ReleaseGroupMBID); err != nil {
		return
	}
	trackID, err = r.Track(kept, ids, shown, in.Artist, in.Track, in.RecordingMBID, in.DurationMs)
	return
}

// Insert stores one listen for userID. It returns false when the listen is a
// duplicate (same track within 30 seconds of an existing listen for that user).
func (r *Resolver) Insert(userID int64, in *ListenInput) (bool, error) {
	if err := in.Clean(); err != nil {
		return false, err
	}
	artistID, albumID, trackID, err := r.Resolve(in)
	if err != nil {
		return false, err
	}
	// Remember every external id (LB msid, recording mbid) pointing at this
	// track: one track often has several recording mbids.
	for _, ref := range append([]string{in.MSID, in.RecordingMBID}, in.Refs...) {
		if ref == "" {
			continue
		}
		if _, err := r.tx.Exec(`INSERT OR IGNORE INTO track_msids(msid, track_id) VALUES(?,?)`, strings.ToLower(ref), trackID); err != nil {
			return false, err
		}
	}
	var dup int
	r.tx.QueryRow(`SELECT 1 FROM listens WHERE user_id=? AND track_id=? AND listened_at BETWEEN ? AND ? LIMIT 1`,
		userID, trackID, in.ListenedAt-30, in.ListenedAt+30).Scan(&dup)
	if dup == 1 {
		return false, nil
	}
	var extra any
	if len(in.Extra) > 0 && string(in.Extra) != "null" && string(in.Extra) != "{}" {
		extra = string(in.Extra)
	}
	res, err := r.tx.Exec(`INSERT OR IGNORE INTO listens(user_id,listened_at,track_id,artist_id,album_id,client,source,extra) VALUES(?,?,?,?,?,?,?,?)`,
		userID, in.ListenedAt, trackID, artistID, nullInt(albumID), nullStr(in.Client), nullStr(in.Source), extra)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AddListens inserts a batch of listens for userID in one transaction.
func (s *Store) AddListens(ctx context.Context, userID int64, ins []ListenInput) (added int, err error) {
	err = s.Write(ctx, func(tx *sql.Tx) error {
		r := NewResolver(tx)
		for i := range ins {
			ok, err := r.Insert(userID, &ins[i])
			if err != nil {
				return err
			}
			if ok {
				added++
			}
		}
		return nil
	})
	return
}

// nowPlayingDefault is how long a now-playing entry lasts when the track
// duration is unknown.
const nowPlayingDefault = 600

// SetNowPlaying records the currently playing track for userID. It expires
// after the track duration (or 10 minutes when unknown).
func (s *Store) SetNowPlaying(ctx context.Context, userID int64, in ListenInput) error {
	if err := in.Clean(); err != nil {
		return err
	}
	return s.Write(ctx, func(tx *sql.Tx) error {
		r := NewResolver(tx)
		_, albumID, trackID, err := r.Resolve(&in)
		if err != nil {
			return err
		}
		now := time.Now().Unix()
		exp := now + nowPlayingDefault
		if in.DurationMs > 0 {
			exp = now + in.DurationMs/1000 + 30
		}
		_, err = tx.Exec(`INSERT OR REPLACE INTO now_playing(user_id,track_id,album_id,client,started_at,expires_at) VALUES(?,?,?,?,?,?)`,
			userID, trackID, nullInt(albumID), nullStr(in.Client), now, exp)
		return err
	})
}

type NowPlaying struct {
	Listen
	StartedAt int64 `json:"started_at"`
}

func (s *Store) NowPlaying(ctx context.Context, userID int64) (*NowPlaying, error) {
	var np NowPlaying
	var albumID sql.NullInt64
	var client sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT track_id, album_id, client, started_at FROM now_playing WHERE user_id=? AND expires_at > ?`, userID, time.Now().Unix()).
		Scan(&np.TrackID, &albumID, &client, &np.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT t.title, t.mbid, t.msid, t.duration_ms, ut.loved_at IS NOT NULL, a.id, t.credit
		FROM tracks t JOIN artists a ON a.id=t.artist_id
		LEFT JOIN user_tracks ut ON ut.track_id=t.id AND ut.user_id=?
		WHERE t.id=?`, userID, np.TrackID).
		Scan(&np.Track, &np.TrackMBID, &np.MSID, &np.DurationMs, &np.Loved, &np.ArtistID, &np.Artist)
	if err != nil {
		return nil, err
	}
	if albumID.Valid {
		np.AlbumID = albumID.Int64
		s.db.QueryRowContext(ctx, `SELECT title FROM albums WHERE id=?`, albumID.Int64).Scan(&np.Album)
	}
	np.Client = client.String
	np.Artists = s.creditsFor(ctx, []int64{np.TrackID})[np.TrackID]
	np.ListenedAt = np.StartedAt
	return &np, nil
}

// SettleNowPlaying updates userID's now-playing entry after listens came in.
func (s *Store) SettleNowPlaying(ctx context.Context, userID int64, ins []ListenInput) error {
	var npTrack, started, expires int64
	err := s.db.QueryRowContext(ctx, `SELECT track_id, started_at, expires_at FROM now_playing WHERE user_id=?`, userID).Scan(&npTrack, &started, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Write(ctx, func(tx *sql.Tx) error {
		r := NewResolver(tx)
		for i := range ins {
			in := ins[i]
			if in.Clean() != nil {
				continue
			}
			_, _, trackID, err := r.Resolve(&in)
			if err != nil {
				return err
			}
			if trackID == npTrack {
				// the duration may only come with the listen
				if in.DurationMs > 0 && expires == started+nowPlayingDefault {
					_, err = tx.Exec(`UPDATE now_playing SET expires_at=? WHERE user_id=? AND track_id=?`, started+in.DurationMs/1000+30, userID, npTrack)
					if err != nil {
						return err
					}
				}
				continue
			}
			if in.ListenedAt > started {
				_, err = tx.Exec(`DELETE FROM now_playing WHERE user_id=? AND track_id=? AND started_at=?`, userID, npTrack, started)
				return err
			}
		}
		return nil
	})
}

// Listen is a stored listen joined with its metadata.
type Listen struct {
	ID         int64       `json:"id"`
	ListenedAt int64       `json:"listened_at"`
	TrackID    int64       `json:"track_id"`
	Track      string      `json:"track"`
	TrackMBID  *string     `json:"recording_mbid,omitempty"`
	MSID       string      `json:"recording_msid"`
	ArtistID   int64       `json:"artist_id"`
	Artist     string      `json:"artist"` // full credit, e.g. "A feat. B"
	ArtistMBID *string     `json:"artist_mbid,omitempty"`
	Artists    []ArtistRef `json:"artists,omitempty"` // credited artists (when more than one)
	AlbumID    int64       `json:"album_id,omitempty"`
	Album      string      `json:"album,omitempty"`
	AlbumMBID  *string     `json:"release_mbid,omitempty"`
	DurationMs *int64      `json:"duration_ms,omitempty"`
	Loved      bool        `json:"loved"`
	Client     string      `json:"client,omitempty"`
}

// ListenQuery filters stored listens for a specific user. Times are unix
// seconds; zero means unbounded. Results are newest first unless Ascending is set.
type ListenQuery struct {
	UserID         int64
	Min, Max       int64 // inclusive min, exclusive max
	CursorBefore   int64 // descending cursor: listened_at
	CursorBeforeID int64 // descending cursor: listen id (optional tie-breaker)
	CursorAfter    int64 // ascending cursor: listened_at
	CursorAfterID  int64 // ascending cursor: listen id (optional tie-breaker)
	ArtistID       int64
	AlbumID        int64
	TrackID        int64
	Search         string // matches artist credit, track and album title
	Limit          int
	Ascending      bool
}

const listenCols = `l.id, l.listened_at, t.id, t.title, t.mbid, t.msid, a.id, t.credit, a.mbid,
	coalesce(al.id,0), coalesce(al.title,''), al.mbid, t.duration_ms, ut.loved_at IS NOT NULL, coalesce(l.client,'')`

const listenJoins = ` FROM listens l JOIN tracks t ON t.id=l.track_id JOIN artists a ON a.id=l.artist_id LEFT JOIN albums al ON al.id=l.album_id LEFT JOIN user_tracks ut ON ut.user_id=l.user_id AND ut.track_id=l.track_id`
const artistListenJoins = ` FROM listen_artists la JOIN listens l ON l.id=la.listen_id JOIN tracks t ON t.id=l.track_id JOIN artists a ON a.id=l.artist_id LEFT JOIN albums al ON al.id=l.album_id LEFT JOIN user_tracks ut ON ut.user_id=l.user_id AND ut.track_id=l.track_id`

func scanListen(rows interface{ Scan(...any) error }) (Listen, error) {
	var l Listen
	err := rows.Scan(&l.ID, &l.ListenedAt, &l.TrackID, &l.Track, &l.TrackMBID, &l.MSID, &l.ArtistID, &l.Artist, &l.ArtistMBID,
		&l.AlbumID, &l.Album, &l.AlbumMBID, &l.DurationMs, &l.Loved, &l.Client)
	return l, err
}

func listenFilter(q ListenQuery, includeCursor bool) (timeCol, idCol string, where []string, args []any) {
	timeCol, idCol = "l.listened_at", "l.id"
	if q.ArtistID > 0 {
		timeCol, idCol = "la.listened_at", "la.listen_id"
		where = append(where, "la.user_id = ?", "la.artist_id = ?")
		args = append(args, q.UserID, q.ArtistID)
	} else {
		where = append(where, "l.user_id = ?")
		args = append(args, q.UserID)
	}
	if q.Min > 0 {
		where = append(where, timeCol+" >= ?")
		args = append(args, q.Min)
	}
	if q.Max > 0 {
		where = append(where, timeCol+" < ?")
		args = append(args, q.Max)
	}
	if q.AlbumID > 0 {
		where = append(where, "l.album_id = ?")
		args = append(args, q.AlbumID)
	}
	if q.TrackID > 0 {
		where = append(where, "l.track_id = ?")
		args = append(args, q.TrackID)
	}
	if term := Key(q.Search); term != "" {
		where = append(where, "instr(t.credit_key || ' ' || t.title_key || ' ' || coalesce(al.title_key,''), ?) > 0")
		args = append(args, term)
	}
	if includeCursor {
		if q.CursorBefore > 0 {
			if q.CursorBeforeID > 0 {
				where = append(where, fmt.Sprintf("(%s, %s) < (?, ?)", timeCol, idCol))
				args = append(args, q.CursorBefore, q.CursorBeforeID)
			} else {
				where = append(where, timeCol+" < ?")
				args = append(args, q.CursorBefore)
			}
		}
		if q.CursorAfter > 0 {
			if q.CursorAfterID > 0 {
				where = append(where, fmt.Sprintf("(%s, %s) > (?, ?)", timeCol, idCol))
				args = append(args, q.CursorAfter, q.CursorAfterID)
			} else {
				where = append(where, timeCol+" > ?")
				args = append(args, q.CursorAfter)
			}
		}
	}
	return timeCol, idCol, where, args
}

func (s *Store) Listens(ctx context.Context, q ListenQuery) ([]Listen, error) {
	timeCol, idCol, where, args := listenFilter(q, true)
	if q.Limit <= 0 || q.Limit > 1001 {
		q.Limit = 100
	}
	joins := listenJoins
	if q.ArtistID > 0 {
		joins = artistListenJoins
	}
	sqlq := "SELECT " + listenCols + joins
	if len(where) > 0 {
		sqlq += " WHERE " + strings.Join(where, " AND ")
	}
	if q.Ascending {
		sqlq += fmt.Sprintf(" ORDER BY %s ASC, %s ASC", timeCol, idCol)
	} else {
		sqlq += fmt.Sprintf(" ORDER BY %s DESC, %s DESC", timeCol, idCol)
	}
	sqlq += fmt.Sprintf(" LIMIT %d", q.Limit)
	rows, err := s.db.QueryContext(ctx, sqlq, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Listen{}
	for rows.Next() {
		l, err := scanListen(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	s.attachListenCredits(ctx, out)
	return out, nil
}

// CountListens returns the number of listens matching q, ignoring pagination cursors.
func (s *Store) CountListens(ctx context.Context, q ListenQuery) (int64, error) {
	_, _, where, args := listenFilter(q, false)
	from := " FROM listens l"
	if q.ArtistID > 0 {
		if q.AlbumID > 0 || q.TrackID > 0 {
			from = " FROM listen_artists la JOIN listens l ON l.id=la.listen_id"
		} else {
			from = " FROM listen_artists la"
		}
	}
	if Key(q.Search) != "" {
		from = listenJoins
		if q.ArtistID > 0 {
			from = artistListenJoins
		}
	}
	sqlq := "SELECT count(*)" + from
	if len(where) > 0 {
		sqlq += " WHERE " + strings.Join(where, " AND ")
	}
	var n int64
	err := s.db.QueryRowContext(ctx, sqlq, args...).Scan(&n)
	return n, err
}

func (s *Store) attachListenCredits(ctx context.Context, ls []Listen) {
	ids := make([]int64, len(ls))
	for i := range ls {
		ids[i] = ls[i].TrackID
	}
	cr := s.creditsFor(ctx, ids)
	for i := range ls {
		if c := cr[ls[i].TrackID]; len(c) > 1 {
			ls[i].Artists = c
		}
	}
}

func (s *Store) ListenCount(ctx context.Context, userID int64) (n int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=?`, userID).Scan(&n)
	return
}

func (s *Store) TotalListenCount(ctx context.Context) (n int64, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens`).Scan(&n)
	return
}

func (s *Store) DeleteListen(ctx context.Context, userID, id int64) (bool, error) {
	n, err := s.DeleteListens(ctx, userID, []int64{id})
	return n > 0, err
}

// DeleteListenByMSID implements ListenBrainz' delete-listen semantics for userID.
func (s *Store) DeleteListenByMSID(ctx context.Context, userID, listenedAt int64, msid string) (bool, error) {
	var n int64
	err := s.Write(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM listens WHERE user_id=?1 AND listened_at=?2 AND track_id IN (SELECT id FROM tracks WHERE msid=?3 OR mbid=?3 UNION SELECT track_id FROM track_msids WHERE msid=?3)`, userID, listenedAt, strings.ToLower(msid))
		if err != nil {
			return err
		}
		defer rows.Close()
		var ids []int64
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		n, err = deleteListens(tx, userID, ids)
		return err
	})
	return n > 0, err
}

// LatestListen returns the newest listen timestamp for userID, or 0.
func (s *Store) LatestListen(ctx context.Context, userID int64, source string) (ts int64) {
	if source == "" {
		s.db.QueryRowContext(ctx, `SELECT coalesce(max(listened_at),0) FROM listens WHERE user_id=?`, userID).Scan(&ts)
	} else {
		s.db.QueryRowContext(ctx, `SELECT coalesce(max(listened_at),0) FROM listens WHERE user_id=? AND source=?`, userID, source).Scan(&ts)
	}
	return
}
