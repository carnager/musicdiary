// Package store is the SQLite persistence layer of musicdiary.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	_ "modernc.org/sqlite"
)

// Store wraps the database. Reads run concurrently; writes are serialized
// through wmu so that SQLite never has to fight over the write lock.
type Store struct {
	db  *sql.DB
	wmu sync.Mutex
	loc atomic.Pointer[time.Location]
	ver atomic.Int64
}

// Version changes whenever data was written; used for response caching.
func (s *Store) Version() int64 { return s.ver.Load() }

const schema = `
CREATE TABLE IF NOT EXISTS settings (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS tokens (
	token      TEXT PRIMARY KEY,
	name       TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_used  INTEGER
);

CREATE TABLE IF NOT EXISTS artists (
	id           INTEGER PRIMARY KEY,
	name         TEXT NOT NULL,
	name_key     TEXT NOT NULL UNIQUE,
	mbid         TEXT,
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	image        TEXT,            -- cached file name
	image_source TEXT,
	info         TEXT,            -- JSON blob with MusicBrainz/Deezer metadata
	enriched_at  INTEGER
);

CREATE TABLE IF NOT EXISTS albums (
	id           INTEGER PRIMARY KEY,
	artist_id    INTEGER NOT NULL REFERENCES artists(id),
	title        TEXT NOT NULL,
	title_key    TEXT NOT NULL,
	mbid         TEXT,
	rg_mbid      TEXT,
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	image        TEXT,
	image_source TEXT,
	info         TEXT,
	enriched_at  INTEGER,
	UNIQUE(artist_id, title_key)
);

CREATE TABLE IF NOT EXISTS tracks (
	id           INTEGER PRIMARY KEY,
	artist_id    INTEGER NOT NULL REFERENCES artists(id), -- primary artist
	credit       TEXT NOT NULL,   -- artist credit as scrobbled, e.g. "A feat. B"
	credit_key   TEXT NOT NULL,
	title        TEXT NOT NULL,
	title_key    TEXT NOT NULL,
	mbid         TEXT,
	msid         TEXT NOT NULL,
	duration_ms  INTEGER,
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	loved_at     INTEGER,
	UNIQUE(credit_key, title_key)
);
CREATE INDEX IF NOT EXISTS tracks_artist ON tracks(artist_id);

-- every artist credited on a track (shown=0: only mentioned in the title)
CREATE TABLE IF NOT EXISTS track_artists (
	track_id    INTEGER NOT NULL REFERENCES tracks(id),
	artist_id   INTEGER NOT NULL REFERENCES artists(id),
	position    INTEGER NOT NULL,
	join_phrase TEXT NOT NULL DEFAULT '',
	shown       INTEGER NOT NULL DEFAULT 1,
	PRIMARY KEY (track_id, artist_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS track_artists_artist ON track_artists(artist_id, track_id);

CREATE INDEX IF NOT EXISTS tracks_mbid ON tracks(mbid) WHERE mbid IS NOT NULL;
CREATE INDEX IF NOT EXISTS tracks_msid ON tracks(msid);
CREATE INDEX IF NOT EXISTS tracks_loved ON tracks(loved_at) WHERE loved_at IS NOT NULL;
CREATE INDEX IF NOT EXISTS artists_first ON artists(first_listen);
CREATE INDEX IF NOT EXISTS artists_mbid ON artists(mbid) WHERE mbid IS NOT NULL;
CREATE INDEX IF NOT EXISTS albums_first ON albums(first_listen);
CREATE INDEX IF NOT EXISTS tracks_first ON tracks(first_listen);
CREATE INDEX IF NOT EXISTS artists_enrich ON artists(enriched_at, plays);
CREATE INDEX IF NOT EXISTS albums_enrich ON albums(enriched_at, plays);

CREATE TABLE IF NOT EXISTS listens (
	id          INTEGER PRIMARY KEY,
	listened_at INTEGER NOT NULL,
	track_id    INTEGER NOT NULL REFERENCES tracks(id),
	artist_id   INTEGER NOT NULL REFERENCES artists(id),
	album_id    INTEGER REFERENCES albums(id),
	client      TEXT,
	source      TEXT,
	extra       TEXT,
	UNIQUE(listened_at, track_id)
);
CREATE INDEX IF NOT EXISTS listens_time ON listens(listened_at, artist_id, album_id, track_id);
CREATE INDEX IF NOT EXISTS listens_artist ON listens(artist_id, listened_at);
CREATE INDEX IF NOT EXISTS listens_album ON listens(album_id, listened_at);
CREATE INDEX IF NOT EXISTS listens_track ON listens(track_id, listened_at);

-- one row per credited artist and listen; artist statistics use this table
CREATE TABLE IF NOT EXISTS listen_artists (
	artist_id   INTEGER NOT NULL,
	listened_at INTEGER NOT NULL,
	listen_id   INTEGER NOT NULL,
	PRIMARY KEY (artist_id, listened_at, listen_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS listen_artists_time ON listen_artists(listened_at, artist_id);
CREATE INDEX IF NOT EXISTS listen_artists_listen ON listen_artists(listen_id);

CREATE TRIGGER IF NOT EXISTS listens_ai AFTER INSERT ON listens BEGIN
	INSERT OR IGNORE INTO listen_artists(artist_id, listened_at, listen_id)
		SELECT artist_id, NEW.listened_at, NEW.id FROM track_artists WHERE track_id = NEW.track_id;
	UPDATE tracks SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.track_id;
	UPDATE albums SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.album_id;
END;

CREATE TRIGGER IF NOT EXISTS listens_ad AFTER DELETE ON listens BEGIN
	DELETE FROM listen_artists WHERE listen_id = OLD.id;
	UPDATE tracks SET plays = plays - 1,
		first_listen = (SELECT min(listened_at) FROM listens WHERE track_id = OLD.track_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE track_id = OLD.track_id)
		WHERE id = OLD.track_id;
	UPDATE albums SET plays = plays - 1,
		first_listen = (SELECT min(listened_at) FROM listens WHERE album_id = OLD.album_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE album_id = OLD.album_id)
		WHERE id = OLD.album_id;
END;

CREATE TRIGGER IF NOT EXISTS listen_artists_ai AFTER INSERT ON listen_artists BEGIN
	UPDATE artists SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.artist_id;
END;

CREATE TRIGGER IF NOT EXISTS listen_artists_ad AFTER DELETE ON listen_artists BEGIN
	UPDATE artists SET plays = plays - 1,
		first_listen = (SELECT min(listened_at) FROM listen_artists WHERE artist_id = OLD.artist_id),
		last_listen  = (SELECT max(listened_at) FROM listen_artists WHERE artist_id = OLD.artist_id)
		WHERE id = OLD.artist_id;
END;

-- recording_msids assigned by ListenBrainz (from imports), so feedback and
-- deletes referencing them can be resolved.
CREATE TABLE IF NOT EXISTS track_msids (
	msid     TEXT PRIMARY KEY,
	track_id INTEGER NOT NULL REFERENCES tracks(id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS now_playing (
	id         INTEGER PRIMARY KEY CHECK (id = 1),
	track_id   INTEGER NOT NULL,
	album_id   INTEGER,
	client     TEXT,
	started_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS import_jobs (
	id          INTEGER PRIMARY KEY,
	kind        TEXT NOT NULL,
	params      TEXT,
	status      TEXT NOT NULL,
	imported    INTEGER NOT NULL DEFAULT 0,
	skipped     INTEGER NOT NULL DEFAULT 0,
	loved       INTEGER NOT NULL DEFAULT 0,
	message     TEXT,
	started_at  INTEGER NOT NULL,
	finished_at INTEGER
);

CREATE TABLE IF NOT EXISTS relay_queue (
	id         INTEGER PRIMARY KEY,
	payload    TEXT NOT NULL,   -- one ListenBrainz listen as JSON
	created_at INTEGER NOT NULL,
	attempts   INTEGER NOT NULL DEFAULT 0,
	next_try   INTEGER NOT NULL DEFAULT 0
);

CREATE TABLE IF NOT EXISTS sessions (
	id         TEXT PRIMARY KEY,
	expires_at INTEGER NOT NULL
);
`

// Open opens (and migrates) the database at path.
func Open(path string, loc *time.Location) (*Store, error) {
	dsn := "file:" + path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)&_pragma=cache_size(-65536)&_pragma=temp_store(MEMORY)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	db.SetConnMaxIdleTime(5 * time.Minute)
	var hasTracks, hasCredit int
	db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE name='tracks'`).Scan(&hasTracks)
	db.QueryRow(`SELECT count(*) FROM pragma_table_info('tracks') WHERE name='credit'`).Scan(&hasCredit)
	if hasTracks == 1 && hasCredit == 0 {
		db.Close()
		return nil, fmt.Errorf("%s was created by an incompatible development version; move it away and re-import", path)
	}
	// Left over from the removed music library scan; covers it found stay.
	db.Exec(`DROP TABLE IF EXISTS library_albums; DELETE FROM settings WHERE key='library_paths'`)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if loc == nil {
		loc = time.Local
	}
	st := &Store{db: db}
	st.loc.Store(loc)
	return st, nil
}

func (s *Store) Close() error { return s.db.Close() }

// MarkInterruptedJobs fails jobs left "running" by a previous server process.
// Only the server calls this; CLI commands may run alongside it.
func (s *Store) MarkInterruptedJobs() {
	s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE import_jobs SET status='failed', message='interrupted (server restarted)', finished_at=? WHERE status IN ('running','queued')`, time.Now().Unix())
		return err
	})
}

// DB exposes the raw handle for read queries in sibling packages.
func (s *Store) DB() *sql.DB { return s.db }

// Location is the time zone used for all calendar based statistics.
func (s *Store) Location() *time.Location {
	if loc := s.loc.Load(); loc != nil {
		return loc
	}
	return time.Local
}

func (s *Store) SetLocation(loc *time.Location) {
	if loc != nil {
		s.loc.Store(loc)
	}
}

// Write runs fn inside a serialized write transaction.
func (s *Store) Write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	s.wmu.Lock()
	defer s.wmu.Unlock()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		tx.Rollback()
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.ver.Add(1)
	return nil
}

// Key normalizes a name for identity matching: case-folded, whitespace
// collapsed, typographic quotes unified.
func Key(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '’', '‘', '`', '´':
			return '\''
		case '“', '”':
			return '"'
		case '‐', '‑', '–', '—':
			return '-'
		}
		if unicode.IsSpace(r) {
			return ' '
		}
		return unicode.ToLower(r)
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func nullStr(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func nullInt(i int64) any {
	if i == 0 {
		return nil
	}
	return i
}
