package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

var ErrNotFound = errors.New("not found")

type Artist struct {
	ID          int64           `json:"id"`
	Name        string          `json:"name"`
	MBID        *string         `json:"mbid,omitempty"`
	Plays       int64           `json:"plays"`
	FirstListen *int64          `json:"first_listen,omitempty"`
	LastListen  *int64          `json:"last_listen,omitempty"`
	HasImage    bool            `json:"has_image"`
	Info        json.RawMessage `json:"info,omitempty"`
}

type Album struct {
	ID          int64           `json:"id"`
	Title       string          `json:"title"`
	ArtistID    int64           `json:"artist_id"`
	Artist      string          `json:"artist"`
	MBID        *string         `json:"mbid,omitempty"`
	RGMBID      *string         `json:"release_group_mbid,omitempty"`
	Plays       int64           `json:"plays"`
	FirstListen *int64          `json:"first_listen,omitempty"`
	LastListen  *int64          `json:"last_listen,omitempty"`
	HasImage    bool            `json:"has_image"`
	Info        json.RawMessage `json:"info,omitempty"`
}

type Track struct {
	ID          int64       `json:"id"`
	Title       string      `json:"title"`
	ArtistID    int64       `json:"artist_id"`
	Artist      string      `json:"artist"`
	AlbumID     int64       `json:"album_id,omitempty"`
	Album       string      `json:"album,omitempty"`
	MBID        *string     `json:"mbid,omitempty"`
	MSID        string      `json:"msid"`
	DurationMs  *int64      `json:"duration_ms,omitempty"`
	Plays       int64       `json:"plays"`
	FirstListen *int64      `json:"first_listen,omitempty"`
	LastListen  *int64      `json:"last_listen,omitempty"`
	LovedAt     *int64      `json:"loved_at,omitempty"`
	Artists     []ArtistRef `json:"artists,omitempty"`
}

func rawJSON(s sql.NullString) json.RawMessage {
	if !s.Valid || s.String == "" {
		return nil
	}
	return json.RawMessage(s.String)
}

func (s *Store) Artist(ctx context.Context, userID, id int64) (*Artist, error) {
	var a Artist
	var info sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT a.id, a.name, a.mbid, coalesce(ua.plays, 0), ua.first_listen, ua.last_listen, a.image IS NOT NULL, a.info
		FROM artists a LEFT JOIN user_artists ua ON ua.artist_id=a.id AND ua.user_id=?
		WHERE a.id=?`, userID, id).
		Scan(&a.ID, &a.Name, &a.MBID, &a.Plays, &a.FirstListen, &a.LastListen, &a.HasImage, &info)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	a.Info = rawJSON(info)
	return &a, err
}

func (s *Store) Album(ctx context.Context, userID, id int64) (*Album, error) {
	var a Album
	var info sql.NullString
	err := s.db.QueryRowContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, al.mbid, al.rg_mbid, coalesce(ua.plays, 0), ua.first_listen, ua.last_listen, al.image IS NOT NULL, al.info
		FROM albums al JOIN artists ar ON ar.id=al.artist_id
		LEFT JOIN user_albums ua ON ua.album_id=al.id AND ua.user_id=?
		WHERE al.id=?`, userID, id).
		Scan(&a.ID, &a.Title, &a.ArtistID, &a.Artist, &a.MBID, &a.RGMBID, &a.Plays, &a.FirstListen, &a.LastListen, &a.HasImage, &info)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	a.Info = rawJSON(info)
	return &a, err
}

// userTrackCols selects track columns scoped to ?1 (user_id).
// Without a named index SQLite reads all listens of the user for each track.
const userTrackCols = `t.id, t.title, a.id, t.credit,
	coalesce((SELECT album_id FROM listens INDEXED BY listens_track WHERE user_id=?1 AND track_id=t.id AND album_id IS NOT NULL GROUP BY album_id ORDER BY count(*) DESC LIMIT 1), 0),
	t.mbid, t.msid, t.duration_ms, coalesce(ut.plays, 0), ut.first_listen, ut.last_listen, ut.loved_at`

func (s *Store) scanTracks(ctx context.Context, q string, args ...any) ([]Track, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Track{}
	for rows.Next() {
		var t Track
		if err := rows.Scan(&t.ID, &t.Title, &t.ArtistID, &t.Artist, &t.AlbumID, &t.MBID, &t.MSID, &t.DurationMs, &t.Plays, &t.FirstListen, &t.LastListen, &t.LovedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	ids := make([]int64, len(out))
	for i := range out {
		ids[i] = out[i].ID
	}
	cr := s.creditsFor(ctx, ids)
	for i := range out {
		if c := cr[out[i].ID]; len(c) > 1 {
			out[i].Artists = c
		}
		if out[i].AlbumID > 0 {
			s.db.QueryRowContext(ctx, `SELECT title FROM albums WHERE id=?`, out[i].AlbumID).Scan(&out[i].Album)
		}
	}
	return out, nil
}

func (s *Store) Track(ctx context.Context, userID, id int64) (*Track, error) {
	ts, err := s.scanTracks(ctx, `SELECT `+userTrackCols+`
		FROM tracks t JOIN artists a ON a.id=t.artist_id
		LEFT JOIN user_tracks ut ON ut.track_id=t.id AND ut.user_id=?1
		WHERE t.id=?2`, userID, id)
	if err != nil {
		return nil, err
	}
	if len(ts) == 0 {
		return nil, ErrNotFound
	}
	return &ts[0], nil
}

// TrackByRef finds a track by recording MBID or MSID.
func (s *Store) TrackByRef(ctx context.Context, mbid, msid string) (int64, error) {
	var id int64
	var err error
	if mbid != "" {
		m := strings.ToLower(mbid)
		err = s.db.QueryRowContext(ctx, `SELECT track_id FROM track_msids WHERE msid=?`, m).Scan(&id)
		if err != nil {
			err = s.db.QueryRowContext(ctx, `SELECT id FROM tracks WHERE mbid=? ORDER BY plays DESC LIMIT 1`, m).Scan(&id)
		}
		if err == nil {
			return id, nil
		}
	}
	if msid != "" {
		m := strings.ToLower(msid)
		err = s.db.QueryRowContext(ctx, `SELECT track_id FROM track_msids WHERE msid=?`, m).Scan(&id)
		if err != nil {
			err = s.db.QueryRowContext(ctx, `SELECT id FROM tracks WHERE msid=?1 OR mbid=?1 LIMIT 1`, m).Scan(&id)
		}
		if err == nil {
			return id, nil
		}
	}
	return 0, ErrNotFound
}

// ArtistAlbums lists the albums of an artist ordered by plays for userID.
func (s *Store) ArtistAlbums(ctx context.Context, userID, artistID int64) ([]Album, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, al.mbid, al.rg_mbid, ua.plays, ua.first_listen, ua.last_listen, al.image IS NOT NULL
		FROM user_albums ua JOIN albums al ON al.id=ua.album_id JOIN artists ar ON ar.id=al.artist_id
		WHERE ua.user_id=? AND al.artist_id=? AND ua.plays>0 ORDER BY ua.plays DESC`, userID, artistID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Album{}
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.Artist, &a.MBID, &a.RGMBID, &a.Plays, &a.FirstListen, &a.LastListen, &a.HasImage); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) ArtistTracks(ctx context.Context, userID, artistID int64, limit, offset int) ([]Track, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_tracks ut
		WHERE ut.user_id=? AND ut.track_id IN (SELECT track_id FROM track_artists WHERE artist_id=?) AND ut.plays>0`, userID, artistID).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	ts, err := s.scanTracks(ctx, `SELECT `+userTrackCols+`
		FROM user_tracks ut JOIN tracks t ON t.id=ut.track_id JOIN artists a ON a.id=t.artist_id
		WHERE ut.user_id=?1 AND t.id IN (SELECT track_id FROM track_artists WHERE artist_id=?2) AND ut.plays>0
		ORDER BY ut.plays DESC, t.title LIMIT ?3 OFFSET ?4`, userID, artistID, limit, offset)
	return ts, total, err
}

func (s *Store) AlbumTracks(ctx context.Context, userID, albumID int64) ([]Track, error) {
	return s.scanTracks(ctx, `SELECT `+userTrackCols+`
		FROM user_tracks ut JOIN tracks t ON t.id=ut.track_id JOIN artists a ON a.id=t.artist_id
		WHERE ut.user_id=?1 AND t.id IN (SELECT DISTINCT track_id FROM listens WHERE user_id=?1 AND album_id=?2)
		ORDER BY ut.plays DESC`, userID, albumID)
}

// --- loved tracks ---------------------------------------------------------

func (s *Store) SetLoved(ctx context.Context, userID, trackID int64, loved bool, at int64) error {
	if at == 0 {
		at = time.Now().Unix()
	}
	return s.Write(ctx, func(tx *sql.Tx) error {
		if loved {
			_, err := tx.Exec(`INSERT INTO user_tracks(user_id, track_id, loved_at) VALUES(?,?,?)
				ON CONFLICT(user_id, track_id) DO UPDATE SET loved_at = coalesce(loved_at, excluded.loved_at)`, userID, trackID, at)
			return err
		}
		if _, err := tx.Exec(`UPDATE user_tracks SET loved_at=NULL WHERE user_id=? AND track_id=?`, userID, trackID); err != nil {
			return err
		}
		_, err := tx.Exec(`DELETE FROM user_tracks WHERE user_id=? AND track_id=? AND plays<=0 AND loved_at IS NULL`, userID, trackID)
		return err
	})
}

// LoveByName loves (creating if needed) a track identified by names for userID.
func (s *Store) LoveByName(ctx context.Context, userID int64, in ListenInput, at int64) (bool, error) {
	if err := in.Clean(); err != nil {
		return false, err
	}
	var changed bool
	err := s.Write(ctx, func(tx *sql.Tx) error {
		r := NewResolver(tx)
		_, _, trackID, err := r.Resolve(&in)
		if err != nil {
			return err
		}
		if in.RecordingMBID != "" {
			// remember the id so later feedback imports resolve instantly
			if _, err := tx.Exec(`INSERT OR IGNORE INTO track_msids(msid, track_id) VALUES(?,?)`, in.RecordingMBID, trackID); err != nil {
				return err
			}
		}
		var prev sql.NullInt64
		tx.QueryRow(`SELECT loved_at FROM user_tracks WHERE user_id=? AND track_id=?`, userID, trackID).Scan(&prev)
		if prev.Valid {
			return nil
		}
		_, err = tx.Exec(`INSERT INTO user_tracks(user_id, track_id, loved_at) VALUES(?,?,?)
			ON CONFLICT(user_id, track_id) DO UPDATE SET loved_at = coalesce(loved_at, excluded.loved_at)`, userID, trackID, at)
		if err != nil {
			return err
		}
		changed = true
		return nil
	})
	return changed, err
}

func (s *Store) Loved(ctx context.Context, userID int64, limit, offset int) ([]Track, int64, error) {
	var total int64
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM user_tracks WHERE user_id=? AND loved_at IS NOT NULL`, userID).Scan(&total)
	ts, err := s.scanTracks(ctx, `SELECT `+userTrackCols+`
		FROM user_tracks ut JOIN tracks t ON t.id=ut.track_id JOIN artists a ON a.id=t.artist_id
		WHERE ut.user_id=?1 AND ut.loved_at IS NOT NULL ORDER BY ut.loved_at DESC LIMIT ?2 OFFSET ?3`, userID, limit, offset)
	return ts, total, err
}

// --- search ---------------------------------------------------------------

type SearchResult struct {
	Artists []Artist `json:"artists"`
	Albums  []Album  `json:"albums"`
	Tracks  []Track  `json:"tracks"`
}

func likeEscape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(Key(s)) + "%"
}

func (s *Store) Search(ctx context.Context, userID int64, q string, limit int) (*SearchResult, error) {
	res := &SearchResult{Artists: []Artist{}, Albums: []Album{}}
	pat := likeEscape(q)
	rows, err := s.db.QueryContext(ctx, `SELECT a.id, a.name, a.mbid, ua.plays, ua.first_listen, ua.last_listen, a.image IS NOT NULL
		FROM user_artists ua JOIN artists a ON a.id=ua.artist_id
		WHERE ua.user_id=? AND a.name_key LIKE ? ESCAPE '\' AND ua.plays>0 ORDER BY ua.plays DESC LIMIT ?`, userID, pat, limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Artist
		rows.Scan(&a.ID, &a.Name, &a.MBID, &a.Plays, &a.FirstListen, &a.LastListen, &a.HasImage)
		res.Artists = append(res.Artists, a)
	}
	rows.Close()
	rows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, ua.plays, al.image IS NOT NULL
		FROM user_albums ua JOIN albums al ON al.id=ua.album_id JOIN artists ar ON ar.id=al.artist_id
		WHERE ua.user_id=? AND al.title_key LIKE ? ESCAPE '\' AND ua.plays>0 ORDER BY ua.plays DESC LIMIT ?`, userID, pat, limit)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a Album
		rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.Artist, &a.Plays, &a.HasImage)
		res.Albums = append(res.Albums, a)
	}
	rows.Close()
	res.Tracks, err = s.scanTracks(ctx, `SELECT `+userTrackCols+`
		FROM user_tracks ut JOIN tracks t ON t.id=ut.track_id JOIN artists a ON a.id=t.artist_id
		WHERE ut.user_id=?1 AND t.title_key LIKE ?2 ESCAPE '\' AND ut.plays>0 ORDER BY ut.plays DESC LIMIT ?3`, userID, pat, limit)
	return res, err
}

// --- settings & tokens ----------------------------------------------------

func (s *Store) Setting(key string) string {
	var v string
	s.db.QueryRow(`SELECT value FROM settings WHERE key=?`, key).Scan(&v)
	return v
}

func (s *Store) SetSetting(key, value string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
		return err
	})
}

type Token struct {
	Token     string `json:"token"`
	Name      string `json:"name"`
	CreatedAt int64  `json:"created_at"`
	LastUsed  *int64 `json:"last_used,omitempty"`
}

func RandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (s *Store) CreateToken(userID int64, name string) (string, error) {
	tok := RandomHex(18)
	err := s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO tokens(token,user_id,name,created_at) VALUES(?,?,?,?)`, tok, userID, name, time.Now().Unix())
		return err
	})
	return tok, err
}

func (s *Store) Tokens(userID int64) ([]Token, error) {
	rows, err := s.db.Query(`SELECT token,name,created_at,last_used FROM tokens WHERE user_id=? ORDER BY created_at`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Token{}
	for rows.Next() {
		var t Token
		rows.Scan(&t.Token, &t.Name, &t.CreatedAt, &t.LastUsed)
		out = append(out, t)
	}
	return out, nil
}

func (s *Store) DeleteToken(userID int64, tok string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM tokens WHERE token=? AND user_id=?`, tok, userID)
		return err
	})
}

// ValidToken checks a token, records its usage (at most once a minute), and
// returns the owning user's ID.
func (s *Store) ValidToken(tok string) (int64, bool) {
	if tok == "" {
		return 0, false
	}
	var userID int64
	var last sql.NullInt64
	if err := s.db.QueryRow(`SELECT user_id, last_used FROM tokens WHERE token=?`, tok).Scan(&userID, &last); err != nil {
		return 0, false
	}
	now := time.Now().Unix()
	if !last.Valid || now-last.Int64 > 60 {
		go s.Write(context.Background(), func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE tokens SET last_used=? WHERE token=?`, now, tok)
			return err
		})
	}
	return userID, true
}

// --- sessions -------------------------------------------------------------

// CreateSession stores a hashed session token for userID and prunes expired sessions.
func (s *Store) CreateSession(userID int64, idHash string, expiresAt int64) error {
	now := time.Now().Unix()
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		tx.Exec(`DELETE FROM sessions WHERE expires_at <= ?`, now)
		_, err := tx.Exec(`INSERT INTO sessions(id, user_id, expires_at) VALUES(?, ?, ?)`, idHash, userID, expiresAt)
		return err
	})
}

// ValidSession reports whether a hashed session token exists and is unexpired,
// returning the owning user's ID.
func (s *Store) ValidSession(idHash string) (int64, bool) {
	if idHash == "" {
		return 0, false
	}
	var userID, exp int64
	if err := s.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE id=?`, idHash).Scan(&userID, &exp); err != nil {
		return 0, false
	}
	if exp <= time.Now().Unix() {
		return 0, false
	}
	return userID, true
}

// DeleteSession removes one session by its hashed token.
func (s *Store) DeleteSession(idHash string) error {
	if idHash == "" {
		return nil
	}
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM sessions WHERE id=?`, idHash)
		return err
	})
}

// ClearUserSessions invalidates all active web sessions for userID.
func (s *Store) ClearUserSessions(userID int64) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
		return err
	})
}

// --- import jobs ----------------------------------------------------------

type ImportJob struct {
	ID         int64  `json:"id"`
	Kind       string `json:"kind"`
	Params     string `json:"params"`
	Status     string `json:"status"`
	Imported   int64  `json:"imported"`
	Skipped    int64  `json:"skipped"`
	Loved      int64  `json:"loved"`
	Message    string `json:"message"`
	StartedAt  int64  `json:"started_at"`
	FinishedAt *int64 `json:"finished_at,omitempty"`
}

func (s *Store) CreateJob(userID int64, kind, params string) (int64, error) {
	var id int64
	err := s.Write(context.Background(), func(tx *sql.Tx) error {
		return tx.QueryRow(`INSERT INTO import_jobs(user_id,kind,params,status,started_at) VALUES(?,?,?,'running',?) RETURNING id`, userID, kind, params, time.Now().Unix()).Scan(&id)
	})
	return id, err
}

func (s *Store) JobOwner(id int64) (int64, bool) {
	var uid int64
	if err := s.db.QueryRow(`SELECT user_id FROM import_jobs WHERE id=?`, id).Scan(&uid); err != nil {
		return 0, false
	}
	return uid, true
}

func (s *Store) UpdateJob(id int64, imported, skipped, loved int64, msg string) {
	s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE import_jobs SET imported=?,skipped=?,loved=?,message=? WHERE id=?`, imported, skipped, loved, msg, id)
		return err
	})
}

func (s *Store) FinishJob(id int64, status, msg string) {
	s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE import_jobs SET status=?,message=?,finished_at=? WHERE id=?`, status, msg, time.Now().Unix(), id)
		return err
	})
}

func (s *Store) Jobs(userID int64, limit int) ([]ImportJob, error) {
	rows, err := s.db.Query(`SELECT id,kind,coalesce(params,''),status,imported,skipped,loved,coalesce(message,''),started_at,finished_at FROM import_jobs WHERE user_id=? ORDER BY id DESC LIMIT ?`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ImportJob{}
	for rows.Next() {
		var j ImportJob
		rows.Scan(&j.ID, &j.Kind, &j.Params, &j.Status, &j.Imported, &j.Skipped, &j.Loved, &j.Message, &j.StartedAt, &j.FinishedAt)
		out = append(out, j)
	}
	return out, nil
}

// --- enrichment accessors -------------------------------------------------

type EnrichTarget struct {
	ID         int64
	Name       string // artist name or album title
	ArtistName string // album artist
	ArtistMBID string
	MBID       string
	RGMBID     string
}

// PendingArtists returns artists never enriched, most played first.
func (s *Store) PendingArtists(limit int) ([]EnrichTarget, error) {
	rows, err := s.db.Query(`SELECT id,name,coalesce(mbid,'') FROM artists WHERE enriched_at IS NULL AND plays>0 ORDER BY plays DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnrichTarget
	for rows.Next() {
		var t EnrichTarget
		rows.Scan(&t.ID, &t.Name, &t.MBID)
		out = append(out, t)
	}
	return out, nil
}

func (s *Store) PendingAlbums(limit int) ([]EnrichTarget, error) {
	rows, err := s.db.Query(`SELECT al.id,al.title,ar.name,coalesce(ar.mbid,''),coalesce(al.mbid,''),coalesce(al.rg_mbid,'')
		FROM albums al JOIN artists ar ON ar.id=al.artist_id WHERE al.enriched_at IS NULL AND al.plays>0 ORDER BY al.plays DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnrichTarget
	for rows.Next() {
		var t EnrichTarget
		rows.Scan(&t.ID, &t.Name, &t.ArtistName, &t.ArtistMBID, &t.MBID, &t.RGMBID)
		out = append(out, t)
	}
	return out, nil
}

func (s *Store) ArtistTarget(id int64) (*EnrichTarget, bool, error) {
	var t EnrichTarget
	var enriched sql.NullInt64
	err := s.db.QueryRow(`SELECT id,name,coalesce(mbid,''),enriched_at FROM artists WHERE id=?`, id).Scan(&t.ID, &t.Name, &t.MBID, &enriched)
	return &t, enriched.Valid, err
}

func (s *Store) AlbumTarget(id int64) (*EnrichTarget, bool, error) {
	var t EnrichTarget
	var enriched sql.NullInt64
	err := s.db.QueryRow(`SELECT al.id,al.title,ar.name,coalesce(ar.mbid,''),coalesce(al.mbid,''),coalesce(al.rg_mbid,''),al.enriched_at
		FROM albums al JOIN artists ar ON ar.id=al.artist_id WHERE al.id=?`, id).
		Scan(&t.ID, &t.Name, &t.ArtistName, &t.ArtistMBID, &t.MBID, &t.RGMBID, &enriched)
	return &t, enriched.Valid, err
}

func (s *Store) SaveArtistEnrichment(id int64, mbid, image, imageSource string, info any) error {
	b, _ := json.Marshal(info)
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM artist_bios WHERE artist_id=?", id); err != nil {
			return err
		}
		_, err := tx.Exec(`UPDATE artists SET mbid=coalesce(mbid,?), image=coalesce(?,image), image_source=coalesce(?,image_source), info=?, enriched_at=? WHERE id=?`,
			nullStr(mbid), nullStr(image), nullStr(imageSource), string(b), time.Now().Unix(), id)
		return err
	})
}

func (s *Store) SaveAlbumEnrichment(id int64, mbid, rgMBID, image, imageSource string, info any) error {
	b, _ := json.Marshal(info)
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE albums SET mbid=coalesce(mbid,?), rg_mbid=coalesce(rg_mbid,?), image=coalesce(?,image), image_source=coalesce(?,image_source), info=?, enriched_at=? WHERE id=?`,
			nullStr(mbid), nullStr(rgMBID), nullStr(image), nullStr(imageSource), string(b), time.Now().Unix(), id)
		return err
	})
}

// ResetEnrichment forces entities to be enriched again.
func (s *Store) ResetEnrichment(kind string, id int64) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		var err error
		switch kind {
		case "artist":
			_, err = tx.Exec(`UPDATE artists SET enriched_at=NULL WHERE id=?`, id)
		case "album":
			_, err = tx.Exec(`UPDATE albums SET enriched_at=NULL WHERE id=?`, id)
		case "missing":
			if _, err = tx.Exec(`UPDATE artists SET enriched_at=NULL WHERE image IS NULL`); err == nil {
				_, err = tx.Exec(`UPDATE albums SET enriched_at=NULL WHERE image IS NULL`)
			}
		}
		return err
	})
}

// Image returns the cached image file name of an entity, whether it has been
// enriched, and whether the entity exists.
func (s *Store) Image(kind string, id int64) (file string, enriched bool, exists bool) {
	var img sql.NullString
	var e sql.NullInt64
	var err error
	switch kind {
	case "artist":
		err = s.db.QueryRow(`SELECT image, enriched_at FROM artists WHERE id=?`, id).Scan(&img, &e)
	case "album":
		err = s.db.QueryRow(`SELECT image, enriched_at FROM albums WHERE id=?`, id).Scan(&img, &e)
	default:
		return "", false, false
	}
	if err != nil {
		return "", false, false
	}
	return img.String, e.Valid, true
}

type EnrichStatus struct {
	ArtistsTotal    int64 `json:"artists_total"`
	ArtistsEnriched int64 `json:"artists_enriched"`
	ArtistsImages   int64 `json:"artists_with_image"`
	AlbumsTotal     int64 `json:"albums_total"`
	AlbumsEnriched  int64 `json:"albums_enriched"`
	AlbumsImages    int64 `json:"albums_with_image"`
}

func (s *Store) EnrichStatus() EnrichStatus {
	var st EnrichStatus
	s.db.QueryRow(`SELECT count(*), count(enriched_at), count(image) FROM artists WHERE plays>0`).Scan(&st.ArtistsTotal, &st.ArtistsEnriched, &st.ArtistsImages)
	s.db.QueryRow(`SELECT count(*), count(enriched_at), count(image) FROM albums WHERE plays>0`).Scan(&st.AlbumsTotal, &st.AlbumsEnriched, &st.AlbumsImages)
	return st
}
