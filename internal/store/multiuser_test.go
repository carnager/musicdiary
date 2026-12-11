package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

func TestMigrateV1SingleUserToMultiUser(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// Create a legacy v1 single-user database manually.
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	legacySchema := `
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE tokens (token TEXT PRIMARY KEY, name TEXT NOT NULL, created_at INTEGER NOT NULL, last_used INTEGER);
CREATE TABLE artists (id INTEGER PRIMARY KEY, name TEXT NOT NULL, name_key TEXT NOT NULL UNIQUE, mbid TEXT, plays INTEGER NOT NULL DEFAULT 0, first_listen INTEGER, last_listen INTEGER, image TEXT, image_source TEXT, info TEXT, enriched_at INTEGER);
CREATE TABLE albums (id INTEGER PRIMARY KEY, artist_id INTEGER NOT NULL REFERENCES artists(id), title TEXT NOT NULL, title_key TEXT NOT NULL, mbid TEXT, rg_mbid TEXT, plays INTEGER NOT NULL DEFAULT 0, first_listen INTEGER, last_listen INTEGER, image TEXT, image_source TEXT, info TEXT, enriched_at INTEGER, UNIQUE(artist_id, title_key));
CREATE TABLE tracks (id INTEGER PRIMARY KEY, artist_id INTEGER NOT NULL REFERENCES artists(id), credit TEXT NOT NULL, credit_key TEXT NOT NULL, title TEXT NOT NULL, title_key TEXT NOT NULL, mbid TEXT, msid TEXT NOT NULL, duration_ms INTEGER, plays INTEGER NOT NULL DEFAULT 0, first_listen INTEGER, last_listen INTEGER, loved_at INTEGER, UNIQUE(credit_key, title_key));
CREATE TABLE track_artists (track_id INTEGER NOT NULL, artist_id INTEGER NOT NULL, position INTEGER NOT NULL, join_phrase TEXT NOT NULL DEFAULT '', shown INTEGER NOT NULL DEFAULT 1, PRIMARY KEY (track_id, artist_id)) WITHOUT ROWID;
CREATE TABLE listens (id INTEGER PRIMARY KEY, listened_at INTEGER NOT NULL, track_id INTEGER NOT NULL, artist_id INTEGER NOT NULL, album_id INTEGER, client TEXT, source TEXT, extra TEXT, UNIQUE(listened_at, track_id));
CREATE TABLE listen_artists (artist_id INTEGER NOT NULL, listened_at INTEGER NOT NULL, listen_id INTEGER NOT NULL, PRIMARY KEY (artist_id, listened_at, listen_id)) WITHOUT ROWID;
CREATE TABLE track_msids (msid TEXT PRIMARY KEY, track_id INTEGER NOT NULL) WITHOUT ROWID;
CREATE TABLE now_playing (id INTEGER PRIMARY KEY CHECK (id = 1), track_id INTEGER NOT NULL, album_id INTEGER, client TEXT, started_at INTEGER NOT NULL, expires_at INTEGER NOT NULL);
CREATE TABLE import_jobs (id INTEGER PRIMARY KEY, kind TEXT NOT NULL, params TEXT, status TEXT NOT NULL, imported INTEGER NOT NULL DEFAULT 0, skipped INTEGER NOT NULL DEFAULT 0, loved INTEGER NOT NULL DEFAULT 0, message TEXT, started_at INTEGER NOT NULL, finished_at INTEGER);
CREATE TABLE relay_queue (id INTEGER PRIMARY KEY, payload TEXT NOT NULL, created_at INTEGER NOT NULL, attempts INTEGER NOT NULL DEFAULT 0, next_try INTEGER NOT NULL DEFAULT 0);
CREATE TABLE sessions (id TEXT PRIMARY KEY, expires_at INTEGER NOT NULL);

INSERT INTO settings VALUES ('username', 'rasi'), ('password_hash', 'pbkdf2$1$salt$hash'), ('public', '1'), ('timezone', 'Europe/Berlin'), ('relay_enabled', '1'), ('relay_url', 'https://lb.example'), ('relay_token', 'lbtok'), ('latest_import', '1700000100'), ('lastfm_key', 'serverkey');
INSERT INTO tokens VALUES ('tok123', 'navidrome', 1700000000, NULL);
INSERT INTO sessions VALUES ('sess123', 2000000000);
INSERT INTO artists VALUES (1, 'Radiohead', 'radiohead', NULL, 1, 1700000000, 1700000000, NULL, NULL, NULL, NULL);
INSERT INTO albums VALUES (1, 1, 'In Rainbows', 'in rainbows', NULL, NULL, 1, 1700000000, 1700000000, NULL, NULL, NULL, NULL);
INSERT INTO tracks VALUES (1, 1, 'Radiohead', 'radiohead', 'Reckoner', 'reckoner', NULL, 'msid-1', 290000, 1, 1700000000, 1700000000, 1700000050);
INSERT INTO track_artists VALUES (1, 1, 0, '', 1);
INSERT INTO listens VALUES (1, 1700000000, 1, 1, 1, 'navidrome', 'listenbrainz-api', NULL);
INSERT INTO listen_artists VALUES (1, 1700000000, 1);
INSERT INTO now_playing VALUES (1, 1, 1, 'navidrome', 1700000000, 2000000000);
INSERT INTO import_jobs VALUES (1, 'file', '{}', 'done', 1, 0, 1, 'ok', 1700000000, 1700000010);
INSERT INTO relay_queue VALUES (1, '{"listened_at":1}', 1700000000, 0, 0);
`
	if _, err := db.Exec(legacySchema); err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Open with current Store: must auto-migrate seamlessly.
	st, err := Open(dbPath, time.UTC)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}
	defer st.Close()

	u, err := st.UserByUsername("rasi")
	if err != nil {
		t.Fatalf("UserByUsername(rasi): %v", err)
	}
	if u.ID != 1 || !u.IsAdmin || !u.Public || u.Timezone != "Europe/Berlin" || !u.RelayEnabled || u.RelayURL != "https://lb.example" || u.RelayToken != "lbtok" || u.LatestImport != 1700000100 || u.PasswordHash != "pbkdf2$1$salt$hash" {
		t.Fatalf("migrated user mismatch: %+v", u)
	}
	if st.Setting("lastfm_key") != "serverkey" {
		t.Fatalf("server setting lost: %q", st.Setting("lastfm_key"))
	}
	if st.Setting("username") != "" || st.Setting("password_hash") != "" {
		t.Fatalf("user settings should have been removed from global settings")
	}
	if uid, ok := st.ValidToken("tok123"); !ok || uid != 1 {
		t.Fatalf("migrated token failed: uid=%d ok=%v", uid, ok)
	}
	if uid, ok := st.ValidSession("sess123"); !ok || uid != 1 {
		t.Fatalf("migrated session failed: uid=%d ok=%v", uid, ok)
	}
	if n, _ := st.ListenCount(ctx, 1); n != 1 {
		t.Fatalf("migrated listen count = %d, want 1", n)
	}
	loved, totalLoved, err := st.Loved(ctx, 1, 10, 0)
	if err != nil || totalLoved != 1 || len(loved) != 1 || loved[0].Title != "Reckoner" {
		t.Fatalf("migrated loved tracks: %+v total=%d err=%v", loved, totalLoved, err)
	}
	if np, err := st.NowPlaying(ctx, 1); err != nil || np == nil || np.Track != "Reckoner" {
		t.Fatalf("migrated now_playing: %+v err=%v", np, err)
	}
	if pending := st.RelayPending(ctx, 1); pending != 1 {
		t.Fatalf("migrated relay_queue = %d, want 1", pending)
	}
	if jobs, err := st.Jobs(1, 10); err != nil || len(jobs) != 1 {
		t.Fatalf("migrated jobs: %+v err=%v", jobs, err)
	}
}

func TestMultiUserStoreIsolationAndDeletion(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	alice, err := st.CreateUser("alice", "hashA", false)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := st.CreateUser("bob", "hashB", false)
	if err != nil {
		t.Fatal(err)
	}

	ts := time.Date(2025, 5, 1, 12, 0, 0, 0, time.UTC).Unix()
	// Both listen to Radiohead at the exact same timestamp (must NOT dedupe across users!).
	if n, err := st.AddListens(ctx, alice.ID, []ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: ts},
		{Artist: "Portishead", Track: "Glory Box", Album: "Dummy", ListenedAt: ts + 300},
	}); err != nil || n != 2 {
		t.Fatalf("alice AddListens: n=%d err=%v", n, err)
	}
	if n, err := st.AddListens(ctx, bob.ID, []ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: ts},
	}); err != nil || n != 1 {
		t.Fatalf("bob AddListens: n=%d err=%v", n, err)
	}

	// Shared catalog: both reference the same Radiohead artist ID, with independent play counts.
	srA, _ := st.Search(ctx, alice.ID, "Radiohead", 5)
	srB, _ := st.Search(ctx, bob.ID, "Radiohead", 5)
	if len(srA.Artists) != 1 || len(srB.Artists) != 1 || srA.Artists[0].ID != srB.Artists[0].ID {
		t.Fatalf("expected shared artist entity: alice=%+v bob=%+v", srA.Artists, srB.Artists)
	}
	// Bob's search must not see Alice's Portishead.
	if srBP, _ := st.Search(ctx, bob.ID, "Portishead", 5); len(srBP.Artists) != 0 {
		t.Fatalf("bob search leaked alice's artist: %+v", srBP.Artists)
	}

	// Love is per-user.
	srT, _ := st.Search(ctx, alice.ID, "Reckoner", 5)
	tid := srT.Tracks[0].ID
	if err := st.SetLoved(ctx, alice.ID, tid, true, ts); err != nil {
		t.Fatal(err)
	}
	trA, _ := st.Track(ctx, alice.ID, tid)
	trB, _ := st.Track(ctx, bob.ID, tid)
	if trA.LovedAt == nil || trB.LovedAt != nil {
		t.Fatalf("loved leaked across users: alice=%v bob=%v", trA.LovedAt, trB.LovedAt)
	}

	// Now playing is per-user.
	st.SetNowPlaying(ctx, alice.ID, ListenInput{Artist: "Portishead", Track: "Roads"})
	st.SetNowPlaying(ctx, bob.ID, ListenInput{Artist: "Radiohead", Track: "Nude"})
	npA, _ := st.NowPlaying(ctx, alice.ID)
	npB, _ := st.NowPlaying(ctx, bob.ID)
	if npA.Track != "Roads" || npB.Track != "Nude" {
		t.Fatalf("now playing cross-talk: alice=%+v bob=%+v", npA, npB)
	}

	// Bob cannot delete Alice's listen.
	lsA, _ := st.Listens(ctx, ListenQuery{UserID: alice.ID, Limit: 10})
	if ok, _ := st.DeleteListen(ctx, bob.ID, lsA[0].ID); ok {
		t.Fatal("bob deleted alice's listen!")
	}

	// Deleting Alice cleans up Alice's listens and updates global artist plays while leaving Bob intact.
	if err := st.DeleteUser(ctx, alice.ID); err != nil {
		t.Fatal(err)
	}
	if n, _ := st.ListenCount(ctx, bob.ID); n != 1 {
		t.Fatalf("bob listen count after deleting alice = %d, want 1", n)
	}
	var globalRHPlays int64
	st.DB().QueryRow(`SELECT plays FROM artists WHERE id=?`, srB.Artists[0].ID).Scan(&globalRHPlays)
	if globalRHPlays != 1 {
		t.Fatalf("global Radiohead plays after deleting alice = %d, want 1", globalRHPlays)
	}
}
