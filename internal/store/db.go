// Package store is the SQLite persistence layer of musicdiary.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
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

CREATE TABLE IF NOT EXISTS users (
	id            INTEGER PRIMARY KEY,
	username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
	password_hash TEXT NOT NULL DEFAULT '',
	is_admin      INTEGER NOT NULL DEFAULT 0,
	public        INTEGER NOT NULL DEFAULT 0,
	timezone      TEXT NOT NULL DEFAULT '',
	relay_enabled INTEGER NOT NULL DEFAULT 0,
	relay_url     TEXT NOT NULL DEFAULT '',
	relay_token   TEXT NOT NULL DEFAULT '',
	relay_edits   INTEGER NOT NULL DEFAULT 0, -- also change and delete relayed listens
	latest_import INTEGER NOT NULL DEFAULT 0,
	created_at    INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS user_home (
 user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 module TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS user_languages (
 user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
 wikipedia TEXT NOT NULL DEFAULT '',
 tmdb TEXT NOT NULL DEFAULT ''
);

CREATE TABLE IF NOT EXISTS tokens (
	token      TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	name       TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	last_used  INTEGER
);
CREATE INDEX IF NOT EXISTS tokens_user ON tokens(user_id);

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

CREATE TABLE IF NOT EXISTS artist_bios (
 artist_id INTEGER NOT NULL REFERENCES artists(id) ON DELETE CASCADE,
 language TEXT NOT NULL,
 bio TEXT NOT NULL,
 page TEXT NOT NULL,
 fetched_at INTEGER NOT NULL,
 PRIMARY KEY(artist_id, language)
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
CREATE INDEX IF NOT EXISTS artists_mbid ON artists(mbid) WHERE mbid IS NOT NULL;
CREATE INDEX IF NOT EXISTS artists_enrich ON artists(enriched_at, plays);
CREATE INDEX IF NOT EXISTS albums_enrich ON albums(enriched_at, plays);

-- per-user entity rollups maintained by triggers on listens / listen_artists
CREATE TABLE IF NOT EXISTS user_artists (
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	artist_id    INTEGER NOT NULL REFERENCES artists(id),
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	PRIMARY KEY (user_id, artist_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS user_artists_first ON user_artists(user_id, first_listen);
CREATE INDEX IF NOT EXISTS user_artists_plays ON user_artists(user_id, plays);

CREATE TABLE IF NOT EXISTS user_albums (
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	album_id     INTEGER NOT NULL REFERENCES albums(id),
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	PRIMARY KEY (user_id, album_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS user_albums_first ON user_albums(user_id, first_listen);
CREATE INDEX IF NOT EXISTS user_albums_plays ON user_albums(user_id, plays);

CREATE TABLE IF NOT EXISTS user_tracks (
	user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	track_id     INTEGER NOT NULL REFERENCES tracks(id),
	plays        INTEGER NOT NULL DEFAULT 0,
	first_listen INTEGER,
	last_listen  INTEGER,
	loved_at     INTEGER,
	PRIMARY KEY (user_id, track_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS user_tracks_first ON user_tracks(user_id, first_listen);
CREATE INDEX IF NOT EXISTS user_tracks_plays ON user_tracks(user_id, plays);
CREATE INDEX IF NOT EXISTS user_tracks_loved ON user_tracks(user_id, loved_at) WHERE loved_at IS NOT NULL;

CREATE TABLE IF NOT EXISTS listens (
	id          INTEGER PRIMARY KEY,
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	listened_at INTEGER NOT NULL,
	track_id    INTEGER NOT NULL REFERENCES tracks(id),
	artist_id   INTEGER NOT NULL REFERENCES artists(id),
	album_id    INTEGER REFERENCES albums(id),
	client      TEXT,
	source      TEXT,
	extra       TEXT,
	UNIQUE(user_id, listened_at, track_id)
);
CREATE INDEX IF NOT EXISTS listens_time ON listens(user_id, listened_at, artist_id, album_id, track_id);
CREATE INDEX IF NOT EXISTS listens_artist ON listens(user_id, artist_id, listened_at);
CREATE INDEX IF NOT EXISTS listens_album ON listens(user_id, album_id, listened_at);
CREATE INDEX IF NOT EXISTS listens_track ON listens(user_id, track_id, listened_at);

-- one row per credited artist and listen; artist statistics use this table
CREATE TABLE IF NOT EXISTS listen_artists (
	user_id     INTEGER NOT NULL,
	artist_id   INTEGER NOT NULL,
	listened_at INTEGER NOT NULL,
	listen_id   INTEGER NOT NULL,
	PRIMARY KEY (user_id, artist_id, listened_at, listen_id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS listen_artists_time ON listen_artists(user_id, listened_at, artist_id);
CREATE INDEX IF NOT EXISTS listen_artists_listen ON listen_artists(listen_id);

-- the delete triggers look up first and last listens across all users
CREATE INDEX IF NOT EXISTS listens_track_time ON listens(track_id, listened_at);
CREATE INDEX IF NOT EXISTS listens_album_time ON listens(album_id, listened_at);
CREATE INDEX IF NOT EXISTS listen_artists_artist_time ON listen_artists(artist_id, listened_at);

CREATE TRIGGER IF NOT EXISTS listens_ai AFTER INSERT ON listens BEGIN
	INSERT OR IGNORE INTO listen_artists(user_id, artist_id, listened_at, listen_id)
		SELECT NEW.user_id, artist_id, NEW.listened_at, NEW.id FROM track_artists WHERE track_id = NEW.track_id;
	UPDATE tracks SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.track_id;
	UPDATE albums SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.album_id;
	INSERT INTO user_tracks(user_id, track_id, plays, first_listen, last_listen)
		VALUES(NEW.user_id, NEW.track_id, 1, NEW.listened_at, NEW.listened_at)
		ON CONFLICT(user_id, track_id) DO UPDATE SET
			plays = plays + 1,
			first_listen = min(coalesce(first_listen, excluded.first_listen), excluded.first_listen),
			last_listen  = max(coalesce(last_listen,  excluded.last_listen),  excluded.last_listen);
	INSERT INTO user_albums(user_id, album_id, plays, first_listen, last_listen)
		SELECT NEW.user_id, NEW.album_id, 1, NEW.listened_at, NEW.listened_at WHERE NEW.album_id IS NOT NULL
		ON CONFLICT(user_id, album_id) DO UPDATE SET
			plays = plays + 1,
			first_listen = min(coalesce(first_listen, excluded.first_listen), excluded.first_listen),
			last_listen  = max(coalesce(last_listen,  excluded.last_listen),  excluded.last_listen);
END;

CREATE TRIGGER IF NOT EXISTS listens_ad AFTER DELETE ON listens BEGIN
	DELETE FROM listen_artists WHERE listen_id = OLD.id;
	UPDATE tracks SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listens WHERE track_id = OLD.track_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE track_id = OLD.track_id)
		WHERE id = OLD.track_id;
	UPDATE albums SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listens WHERE album_id = OLD.album_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE album_id = OLD.album_id)
		WHERE id = OLD.album_id;
	UPDATE user_tracks SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listens WHERE user_id = OLD.user_id AND track_id = OLD.track_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE user_id = OLD.user_id AND track_id = OLD.track_id)
		WHERE user_id = OLD.user_id AND track_id = OLD.track_id;
	DELETE FROM user_tracks WHERE user_id = OLD.user_id AND track_id = OLD.track_id AND plays <= 0 AND loved_at IS NULL;
	UPDATE user_albums SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listens WHERE user_id = OLD.user_id AND album_id = OLD.album_id),
		last_listen  = (SELECT max(listened_at) FROM listens WHERE user_id = OLD.user_id AND album_id = OLD.album_id)
		WHERE user_id = OLD.user_id AND album_id = OLD.album_id;
	DELETE FROM user_albums WHERE user_id = OLD.user_id AND album_id = OLD.album_id AND plays <= 0;
END;

CREATE TRIGGER IF NOT EXISTS listen_artists_ai AFTER INSERT ON listen_artists BEGIN
	UPDATE artists SET plays = plays + 1,
		first_listen = min(coalesce(first_listen, NEW.listened_at), NEW.listened_at),
		last_listen  = max(coalesce(last_listen,  NEW.listened_at), NEW.listened_at)
		WHERE id = NEW.artist_id;
	INSERT INTO user_artists(user_id, artist_id, plays, first_listen, last_listen)
		VALUES(NEW.user_id, NEW.artist_id, 1, NEW.listened_at, NEW.listened_at)
		ON CONFLICT(user_id, artist_id) DO UPDATE SET
			plays = plays + 1,
			first_listen = min(coalesce(first_listen, excluded.first_listen), excluded.first_listen),
			last_listen  = max(coalesce(last_listen,  excluded.last_listen),  excluded.last_listen);
END;

CREATE TRIGGER IF NOT EXISTS listen_artists_ad AFTER DELETE ON listen_artists BEGIN
	UPDATE artists SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listen_artists WHERE artist_id = OLD.artist_id),
		last_listen  = (SELECT max(listened_at) FROM listen_artists WHERE artist_id = OLD.artist_id)
		WHERE id = OLD.artist_id;
	UPDATE user_artists SET plays = max(plays - 1, 0),
		first_listen = (SELECT min(listened_at) FROM listen_artists WHERE user_id = OLD.user_id AND artist_id = OLD.artist_id),
		last_listen  = (SELECT max(listened_at) FROM listen_artists WHERE user_id = OLD.user_id AND artist_id = OLD.artist_id)
		WHERE user_id = OLD.user_id AND artist_id = OLD.artist_id;
	DELETE FROM user_artists WHERE user_id = OLD.user_id AND artist_id = OLD.artist_id AND plays <= 0;
END;

-- recording_msids assigned by ListenBrainz (from imports), so feedback and
-- deletes referencing them can be resolved.
CREATE TABLE IF NOT EXISTS track_msids (
	msid     TEXT PRIMARY KEY,
	track_id INTEGER NOT NULL REFERENCES tracks(id)
) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS now_playing (
	user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
	track_id   INTEGER NOT NULL,
	album_id   INTEGER,
	client     TEXT,
	started_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS import_jobs (
	id          INTEGER PRIMARY KEY,
	user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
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
CREATE INDEX IF NOT EXISTS import_jobs_user ON import_jobs(user_id, id DESC);

CREATE TABLE IF NOT EXISTS relay_queue (
	id         INTEGER PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	payload    TEXT NOT NULL,   -- one ListenBrainz listen or RelayEdit as JSON
	created_at INTEGER NOT NULL,
	attempts   INTEGER NOT NULL DEFAULT 0,
	next_try   INTEGER NOT NULL DEFAULT 0,
	kind       TEXT NOT NULL DEFAULT '' -- '' = listen, 'edit' = RelayEdit
);
CREATE INDEX IF NOT EXISTS relay_queue_user ON relay_queue(user_id, next_try, id);

CREATE TABLE IF NOT EXISTS sessions (
	id         TEXT PRIMARY KEY,
	user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	expires_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS sessions_user ON sessions(user_id);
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

	// Detect legacy single-user database and migrate it to multi-user.
	var hasListens, hasUsers int
	db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='listens'`).Scan(&hasListens)
	db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name='users'`).Scan(&hasUsers)
	if hasListens == 1 && hasUsers == 0 {
		if err := migrateSingleToMulti(db); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate to multi-user: %w", err)
		}
	}

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	for _, c := range [][3]string{
		{"users", "relay_edits", "INTEGER NOT NULL DEFAULT 0"},
		{"relay_queue", "kind", "TEXT NOT NULL DEFAULT ''"},
	} {
		if err := addColumn(db, c[0], c[1], c[2]); err != nil {
			db.Close()
			return nil, fmt.Errorf("migrate %s: %w", c[0], err)
		}
	}
	// Ensure a default admin user exists on fresh databases.
	var userCount int
	db.QueryRow(`SELECT count(*) FROM users`).Scan(&userCount)
	if userCount == 0 {
		if _, err := db.Exec(`INSERT INTO users(id, username, is_admin, created_at) VALUES(1, 'me', 1, ?)`, time.Now().Unix()); err != nil {
			db.Close()
			return nil, fmt.Errorf("seed default user: %w", err)
		}
	}
	if loc == nil {
		loc = time.Local
	}
	st := &Store{db: db}
	st.loc.Store(loc)
	return st, nil
}

// addColumn adds a column that older databases do not have yet.
func addColumn(db *sql.DB, table, column, decl string) error {
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM pragma_table_info(?) WHERE name=?`, table, column).Scan(&n); err != nil || n > 0 {
		return err
	}
	_, err := db.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + decl)
	return err
}

// migrateSingleToMulti upgrades a single-user v1 database in place, assigning
// all existing data and settings to user #1 (admin).
func migrateSingleToMulti(db *sql.DB) error {
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	rollback := true
	defer func() {
		if rollback {
			tx.Rollback()
		}
	}()

	getSetting := func(k string) string {
		var v string
		tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=?`, k).Scan(&v)
		return v
	}

	username := strings.TrimSpace(getSetting("username"))
	if username == "" {
		username = "me"
	}
	pwHash := getSetting("password_hash")
	isPublic := 0
	if getSetting("public") == "1" {
		isPublic = 1
	}
	tz := strings.TrimSpace(getSetting("timezone"))
	relayEnabled := 0
	if getSetting("relay_enabled") == "1" {
		relayEnabled = 1
	}
	relayURL := strings.TrimSpace(getSetting("relay_url"))
	relayToken := strings.TrimSpace(getSetting("relay_token"))
	latestImport, _ := strconv.ParseInt(strings.TrimSpace(getSetting("latest_import")), 10, 64)

	stmts := []string{
		`DROP TRIGGER IF EXISTS listens_ai`,
		`DROP TRIGGER IF EXISTS listens_ad`,
		`DROP TRIGGER IF EXISTS listen_artists_ai`,
		`DROP TRIGGER IF EXISTS listen_artists_ad`,

		`CREATE TABLE users (
			id            INTEGER PRIMARY KEY,
			username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
			password_hash TEXT NOT NULL DEFAULT '',
			is_admin      INTEGER NOT NULL DEFAULT 0,
			public        INTEGER NOT NULL DEFAULT 0,
			timezone      TEXT NOT NULL DEFAULT '',
			relay_enabled INTEGER NOT NULL DEFAULT 0,
			relay_url     TEXT NOT NULL DEFAULT '',
			relay_token   TEXT NOT NULL DEFAULT '',
			latest_import INTEGER NOT NULL DEFAULT 0,
			created_at    INTEGER NOT NULL
		)`,
	}
	for _, q := range stmts {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}

	if _, err := tx.ExecContext(ctx,
		`INSERT INTO users(id, username, password_hash, is_admin, public, timezone, relay_enabled, relay_url, relay_token, latest_import, created_at)
		 VALUES(1, ?, ?, 1, ?, ?, ?, ?, ?, ?, ?)`,
		username, pwHash, isPublic, tz, relayEnabled, relayURL, relayToken, latestImport, time.Now().Unix(),
	); err != nil {
		return err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM settings WHERE key IN ('username','password_hash','public','timezone','relay_enabled','relay_url','relay_token','latest_import')`); err != nil {
		return err
	}

	rebuild := []string{
		// tokens
		`CREATE TABLE tokens_new (
			token      TEXT PRIMARY KEY,
			user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			name       TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			last_used  INTEGER
		)`,
		`INSERT INTO tokens_new(token, user_id, name, created_at, last_used)
			SELECT token, 1, name, created_at, last_used FROM tokens`,
		`DROP TABLE tokens`,
		`ALTER TABLE tokens_new RENAME TO tokens`,

		// sessions
		`CREATE TABLE sessions_new (
			id         TEXT PRIMARY KEY,
			user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			expires_at INTEGER NOT NULL
		)`,
		`INSERT INTO sessions_new(id, user_id, expires_at)
			SELECT id, 1, expires_at FROM sessions`,
		`DROP TABLE sessions`,
		`ALTER TABLE sessions_new RENAME TO sessions`,

		// listens
		`CREATE TABLE listens_new (
			id          INTEGER PRIMARY KEY,
			user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			listened_at INTEGER NOT NULL,
			track_id    INTEGER NOT NULL REFERENCES tracks(id),
			artist_id   INTEGER NOT NULL REFERENCES artists(id),
			album_id    INTEGER REFERENCES albums(id),
			client      TEXT,
			source      TEXT,
			extra       TEXT,
			UNIQUE(user_id, listened_at, track_id)
		)`,
		`INSERT INTO listens_new(id, user_id, listened_at, track_id, artist_id, album_id, client, source, extra)
			SELECT id, 1, listened_at, track_id, artist_id, album_id, client, source, extra FROM listens`,
		`DROP TABLE listens`,
		`ALTER TABLE listens_new RENAME TO listens`,

		// listen_artists
		`CREATE TABLE listen_artists_new (
			user_id     INTEGER NOT NULL,
			artist_id   INTEGER NOT NULL,
			listened_at INTEGER NOT NULL,
			listen_id   INTEGER NOT NULL,
			PRIMARY KEY (user_id, artist_id, listened_at, listen_id)
		) WITHOUT ROWID`,
		`INSERT INTO listen_artists_new(user_id, artist_id, listened_at, listen_id)
			SELECT 1, artist_id, listened_at, listen_id FROM listen_artists`,
		`DROP TABLE listen_artists`,
		`ALTER TABLE listen_artists_new RENAME TO listen_artists`,

		// now_playing
		`CREATE TABLE now_playing_new (
			user_id    INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
			track_id   INTEGER NOT NULL,
			album_id   INTEGER,
			client     TEXT,
			started_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		)`,
		`INSERT INTO now_playing_new(user_id, track_id, album_id, client, started_at, expires_at)
			SELECT 1, track_id, album_id, client, started_at, expires_at FROM now_playing`,
		`DROP TABLE now_playing`,
		`ALTER TABLE now_playing_new RENAME TO now_playing`,

		// import_jobs
		`CREATE TABLE import_jobs_new (
			id          INTEGER PRIMARY KEY,
			user_id     INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			kind        TEXT NOT NULL,
			params      TEXT,
			status      TEXT NOT NULL,
			imported    INTEGER NOT NULL DEFAULT 0,
			skipped     INTEGER NOT NULL DEFAULT 0,
			loved       INTEGER NOT NULL DEFAULT 0,
			message     TEXT,
			started_at  INTEGER NOT NULL,
			finished_at INTEGER
		)`,
		`INSERT INTO import_jobs_new(id, user_id, kind, params, status, imported, skipped, loved, message, started_at, finished_at)
			SELECT id, 1, kind, params, status, imported, skipped, loved, message, started_at, finished_at FROM import_jobs`,
		`DROP TABLE import_jobs`,
		`ALTER TABLE import_jobs_new RENAME TO import_jobs`,

		// relay_queue
		`CREATE TABLE relay_queue_new (
			id         INTEGER PRIMARY KEY,
			user_id    INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			payload    TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			attempts   INTEGER NOT NULL DEFAULT 0,
			next_try   INTEGER NOT NULL DEFAULT 0
		)`,
		`INSERT INTO relay_queue_new(id, user_id, payload, created_at, attempts, next_try)
			SELECT id, 1, payload, created_at, attempts, next_try FROM relay_queue`,
		`DROP TABLE relay_queue`,
		`ALTER TABLE relay_queue_new RENAME TO relay_queue`,

		// per-user rollups
		`CREATE TABLE user_artists (
			user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			artist_id    INTEGER NOT NULL REFERENCES artists(id),
			plays        INTEGER NOT NULL DEFAULT 0,
			first_listen INTEGER,
			last_listen  INTEGER,
			PRIMARY KEY (user_id, artist_id)
		) WITHOUT ROWID`,
		`INSERT INTO user_artists(user_id, artist_id, plays, first_listen, last_listen)
			SELECT 1, id, plays, first_listen, last_listen FROM artists WHERE plays > 0`,

		`CREATE TABLE user_albums (
			user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			album_id     INTEGER NOT NULL REFERENCES albums(id),
			plays        INTEGER NOT NULL DEFAULT 0,
			first_listen INTEGER,
			last_listen  INTEGER,
			PRIMARY KEY (user_id, album_id)
		) WITHOUT ROWID`,
		`INSERT INTO user_albums(user_id, album_id, plays, first_listen, last_listen)
			SELECT 1, id, plays, first_listen, last_listen FROM albums WHERE plays > 0`,

		`CREATE TABLE user_tracks (
			user_id      INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			track_id     INTEGER NOT NULL REFERENCES tracks(id),
			plays        INTEGER NOT NULL DEFAULT 0,
			first_listen INTEGER,
			last_listen  INTEGER,
			loved_at     INTEGER,
			PRIMARY KEY (user_id, track_id)
		) WITHOUT ROWID`,
		`INSERT INTO user_tracks(user_id, track_id, plays, first_listen, last_listen, loved_at)
			SELECT 1, id, plays, first_listen, last_listen, loved_at FROM tracks WHERE plays > 0 OR loved_at IS NOT NULL`,
	}
	for _, q := range rebuild {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return err
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	rollback = false
	return nil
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

// Location is the server default time zone used when a user has not set one.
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

// UserLocation returns the time zone configured for userID, falling back to
// the server default.
func (s *Store) UserLocation(userID int64) *time.Location {
	var tz string
	if err := s.db.QueryRow(`SELECT timezone FROM users WHERE id=?`, userID).Scan(&tz); err == nil && tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			return loc
		}
	}
	return s.Location()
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
