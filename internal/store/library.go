package store

import (
	"context"
	"database/sql"
	"strings"
)

// LibraryAlbum is one album folder of the local music library.
type LibraryAlbum struct {
	Dir         string
	Mtime       int64
	Artist      string
	AlbumArtist string
	Album       string
	MBID        string // MusicBrainz release id
	Cover       string // cover image file, if any
	Embedded    string // audio file with an embedded picture, if no cover file
}

const librarySchema = `
CREATE TABLE IF NOT EXISTS library_albums (
	dir             TEXT PRIMARY KEY,
	mtime           INTEGER NOT NULL,
	artist_key      TEXT NOT NULL,
	albumartist_key TEXT NOT NULL,
	album_key       TEXT NOT NULL,
	album_key2      TEXT NOT NULL, -- without edition suffixes
	artist_fold     TEXT NOT NULL, -- Fold(artist), Fold(albumartist), Fold(StripEdition(album))
	albumartist_fold TEXT NOT NULL,
	album_fold      TEXT NOT NULL,
	mbid            TEXT,
	cover           TEXT,
	embedded        TEXT
);
CREATE INDEX IF NOT EXISTS library_albums_key ON library_albums(album_key);
CREATE INDEX IF NOT EXISTS library_albums_key2 ON library_albums(album_key2);
CREATE INDEX IF NOT EXISTS library_albums_fold ON library_albums(album_fold);
CREATE INDEX IF NOT EXISTS library_albums_mbid ON library_albums(mbid) WHERE mbid IS NOT NULL;
`

// StripEdition removes suffixes like "(Deluxe Edition)" or "[Remastered]".
func StripEdition(title string) string {
	t := title
	for {
		i := strings.LastIndexAny(t, "([")
		if i <= 0 || !strings.ContainsAny(t[i:], ")]") {
			return strings.TrimSpace(t)
		}
		inner := strings.ToLower(t[i:])
		hit := false
		for _, w := range []string{"deluxe", "edition", "remaster", "expanded", "anniversary", "bonus", "version", "special", "explicit", "reissue", "disc", "cd"} {
			if strings.Contains(inner, w) {
				hit = true
				break
			}
		}
		if !hit {
			return strings.TrimSpace(t)
		}
		t = strings.TrimSpace(t[:i])
	}
}

func (s *Store) LibraryMtimes() map[string]int64 {
	out := map[string]int64{}
	rows, err := s.db.Query(`SELECT dir, mtime FROM library_albums`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		var m int64
		rows.Scan(&d, &m)
		out[d] = m
	}
	return out
}

func (s *Store) SaveLibraryAlbums(las []LibraryAlbum) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		for _, la := range las {
			_, err := tx.Exec(`INSERT OR REPLACE INTO library_albums(dir,mtime,artist_key,albumartist_key,album_key,album_key2,artist_fold,albumartist_fold,album_fold,mbid,cover,embedded) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
				la.Dir, la.Mtime, Key(la.Artist), Key(la.AlbumArtist), Key(la.Album), Key(StripEdition(la.Album)),
				Fold(la.Artist), Fold(la.AlbumArtist), Fold(StripEdition(la.Album)),
				nullStr(strings.ToLower(firstMBID(la.MBID))), nullStr(la.Cover), nullStr(la.Embedded))
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// PruneLibrary removes folders that no longer exist.
func (s *Store) PruneLibrary(visited map[string]bool) error {
	var gone []string
	for d := range s.LibraryMtimes() {
		if !visited[d] {
			gone = append(gone, d)
		}
	}
	if len(gone) == 0 {
		return nil
	}
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		for _, d := range gone {
			if _, err := tx.Exec(`DELETE FROM library_albums WHERE dir=?`, d); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Store) LibraryCount() (albums, covers, embedded int64) {
	s.db.QueryRow(`SELECT count(*), count(cover), count(embedded) FROM library_albums`).Scan(&albums, &covers, &embedded)
	return
}

var variousArtists = []string{"various artists", "various", "va", "soundtrack", "soundtracks", "compilation", "original soundtrack"}

// LibraryMatch finds the library folder of an album: by release MBID,
// then by artist and title, then by a unique compilation title.
func (s *Store) LibraryMatch(artist, title, mbid string) (LibraryAlbum, bool) {
	if mbid != "" {
		// exact release id, as long as the titles roughly agree (guards
		// against wrong ids)
		if la, ok := s.libraryRow(`mbid=?`, strings.ToLower(mbid)); ok && similarTitle(title, s.libraryAlbumKey(la.Dir)) {
			return la, true
		}
	}
	ak, tk, tk2 := Key(artist), Key(title), Key(StripEdition(title))
	if la, ok := s.libraryRow(`(album_key IN (?1,?2) OR album_key2 IN (?1,?2)) AND (artist_key=?3 OR albumartist_key=?3)`, tk, tk2, ak); ok {
		return la, true
	}
	// tolerant of punctuation, accents and "&"/"and": "Vs"/"Vs.", "bißchen"/"bisschen"
	if af, tf := Fold(artist), Fold(StripEdition(title)); af != "" && tf != "" {
		if la, ok := s.libraryRow(`album_fold=?1 AND (artist_fold=?2 OR albumartist_fold=?2)`, tf, af); ok {
			return la, true
		}
	}
	ph := strings.TrimSuffix(strings.Repeat("?,", len(variousArtists)), ",")
	args := []any{tk}
	for _, v := range variousArtists {
		args = append(args, v)
	}
	var n int
	s.db.QueryRow(`SELECT count(*) FROM library_albums WHERE album_key=? AND albumartist_key IN (`+ph+`)`, args...).Scan(&n)
	if n == 1 {
		return s.libraryRow(`album_key=? AND albumartist_key IN (`+ph+`)`, args...)
	}
	return LibraryAlbum{}, false
}

func (s *Store) libraryAlbumKey(dir string) string {
	var k string
	s.db.QueryRow(`SELECT album_key FROM library_albums WHERE dir=?`, dir).Scan(&k)
	return k
}

// similarTitle is a loose comparison tolerant of punctuation, accents and
// edition suffixes, but not of different albums.
func similarTitle(a, b string) bool {
	x, y := Fold(StripEdition(a)), Fold(StripEdition(b))
	if x == "" || y == "" {
		return Key(a) == Key(b)
	}
	if x == y || strings.Contains(x, y) || strings.Contains(y, x) {
		return true
	}
	n := 0
	for n < len(x) && n < len(y) && x[n] == y[n] {
		n++
	}
	return n >= 6 || (n >= 3 && n == min(len(x), len(y)))
}

func (s *Store) libraryRow(where string, args ...any) (LibraryAlbum, bool) {
	var la LibraryAlbum
	var cover, emb sql.NullString
	err := s.db.QueryRow(`SELECT dir, cover, embedded FROM library_albums WHERE (`+where+
		`) AND (cover IS NOT NULL OR embedded IS NOT NULL) ORDER BY cover IS NULL, dir LIMIT 1`, args...).Scan(&la.Dir, &cover, &emb)
	la.Cover, la.Embedded = cover.String, emb.String
	return la, err == nil
}

func (s *Store) SetAlbumImage(id int64, file, source string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE albums SET image=?, image_source=? WHERE id=?`, file, source, id)
		return err
	})
}

// AlbumsForLibrary lists played albums that do not have a library cover yet.
func (s *Store) AlbumsForLibrary() ([]EnrichTarget, error) {
	rows, err := s.db.Query(`SELECT al.id, al.title, ar.name, coalesce(al.mbid,'') FROM albums al JOIN artists ar ON ar.id=al.artist_id
		WHERE al.plays>0 AND coalesce(al.image_source,'') <> 'library' ORDER BY al.plays DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []EnrichTarget
	for rows.Next() {
		var t EnrichTarget
		rows.Scan(&t.ID, &t.Name, &t.ArtistName, &t.MBID)
		out = append(out, t)
	}
	return out, rows.Err()
}
