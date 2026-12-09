// Package library uses a local music collection as the preferred artwork
// source: album covers come from cover files in album folders or, when a
// folder has none, from the picture embedded in one of its audio files.
package library

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/dhowden/tag"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"musicdiary/internal/store"
)

// MaxSize is the edge length cached covers are scaled down to.
const MaxSize = 600

var audioExt = map[string]bool{
	".flac": true, ".mp3": true, ".m4a": true, ".mp4": true, ".aac": true, ".alac": true,
	".ogg": true, ".oga": true, ".opus": true, ".wma": true, ".wv": true, ".ape": true, ".dsf": true, ".aiff": true, ".aif": true,
}

var imageExt = map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true, ".gif": true}

// preferred cover file names, best first (without extension)
var coverNames = []string{"cover", "folder", "front", "album", "albumart", "albumartlarge", "thumb"}

type Library struct {
	st       *store.Store
	cacheDir string
	mu       sync.Mutex // one scan at a time
}

func New(st *store.Store, cacheDir string) *Library {
	return &Library{st: st, cacheDir: cacheDir}
}

// Roots returns the configured library folders.
func (l *Library) Roots() []string {
	var out []string
	for _, p := range strings.FieldsFunc(l.st.Setting("library_paths"), func(r rune) bool { return r == '\n' || r == ';' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Progress receives human readable status updates.
type Progress func(msg string, scanned, changed, covers int64)

// Scan walks the library and records one entry per album folder. Folders
// whose modification time is unchanged since the last scan are skipped.
func (l *Library) Scan(ctx context.Context, progress Progress) error {
	if !l.mu.TryLock() {
		return errors.New("a library scan is already running")
	}
	defer l.mu.Unlock()
	roots := l.Roots()
	if len(roots) == 0 {
		return errors.New("no library folders configured")
	}
	known := l.st.LibraryMtimes()
	visited := map[string]bool{}
	var scanned, changed int64
	var batch []store.LibraryAlbum
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		err := l.st.SaveLibraryAlbums(batch)
		batch = batch[:0]
		return err
	}
	for _, root := range roots {
		if _, err := os.Stat(root); err != nil {
			return fmt.Errorf("library folder %s: %w", root, err)
		}
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || !d.IsDir() {
				return nil
			}
			if strings.HasPrefix(d.Name(), ".") && path != root {
				return filepath.SkipDir
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			scanned++
			mtime := info.ModTime().Unix()
			visited[path] = true
			if m, ok := known[path]; ok && m == mtime {
				return nil
			}
			la, ok := scanDir(path)
			if !ok {
				return nil
			}
			la.Mtime = mtime
			changed++
			batch = append(batch, la)
			if len(batch) >= 200 {
				if err := flush(); err != nil {
					return err
				}
			}
			if progress != nil && changed%50 == 0 {
				progress(fmt.Sprintf("scanning library: %d folders, %d albums read", scanned, changed), scanned, changed, 0)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if err := flush(); err != nil {
		return err
	}
	if err := l.st.PruneLibrary(visited); err != nil {
		return err
	}
	if progress != nil {
		progress(fmt.Sprintf("scanned %d folders (%d albums read)", scanned, changed), scanned, changed, 0)
	}
	return nil
}

// scanDir reads one album folder: tags from its first audio file and the
// best cover file, if any.
func scanDir(dir string) (store.LibraryAlbum, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return store.LibraryAlbum{}, false
	}
	var audio []string
	images := map[string]string{} // lower base name without ext -> file
	var anyImage []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		switch {
		case audioExt[ext]:
			audio = append(audio, e.Name())
		case imageExt[ext]:
			base := strings.ToLower(strings.TrimSuffix(e.Name(), filepath.Ext(e.Name())))
			if _, ok := images[base]; !ok {
				images[base] = e.Name()
			}
			anyImage = append(anyImage, e.Name())
		}
	}
	if len(audio) == 0 {
		return store.LibraryAlbum{}, false
	}
	sort.Strings(audio)
	la := store.LibraryAlbum{Dir: dir}
	for _, n := range coverNames {
		if f, ok := images[n]; ok {
			la.Cover = filepath.Join(dir, f)
			break
		}
	}
	if la.Cover == "" && len(anyImage) == 1 {
		la.Cover = filepath.Join(dir, anyImage[0])
	}
	// read tags from the first readable audio file
	for _, a := range audio {
		p := filepath.Join(dir, a)
		f, err := os.Open(p)
		if err != nil {
			continue
		}
		m, err := tag.ReadFrom(f)
		f.Close()
		if err != nil {
			continue
		}
		la.Artist = m.Artist()
		la.AlbumArtist = m.AlbumArtist()
		la.Album = m.Album()
		la.MBID = albumMBID(m.Raw())
		if la.Cover == "" && m.Picture() != nil && len(m.Picture().Data) > 0 {
			la.Embedded = p
		}
		break
	}
	if la.Album == "" {
		return store.LibraryAlbum{}, false
	}
	return la, true
}

func albumMBID(raw map[string]interface{}) string {
	for k, v := range raw {
		lk := strings.ToLower(k)
		var s string
		switch x := v.(type) {
		case string:
			s = x
		case []byte:
			s = string(x)
		case *tag.Comm:
			if strings.EqualFold(x.Description, "MusicBrainz Album Id") {
				return strings.TrimSpace(x.Text)
			}
			continue
		default:
			continue
		}
		if lk == "musicbrainz_albumid" || lk == "musicbrainz album id" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// CoverImage loads, scales and JPEG-encodes a library cover.
func CoverImage(la store.LibraryAlbum) ([]byte, error) {
	var data []byte
	var err error
	switch {
	case la.Cover != "":
		data, err = os.ReadFile(la.Cover)
	case la.Embedded != "":
		var f *os.File
		if f, err = os.Open(la.Embedded); err == nil {
			var m tag.Metadata
			m, err = tag.ReadFrom(f)
			f.Close()
			if err == nil {
				if p := m.Picture(); p != nil {
					data = p.Data
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("no image")
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if w, h := b.Dx(), b.Dy(); w > MaxSize || h > MaxSize {
		nw, nh := MaxSize, MaxSize
		if w > h {
			nh = h * MaxSize / w
		} else {
			nw = w * MaxSize / h
		}
		dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// ApplyCover writes the library cover for an album into the image cache.
// It reports whether a cover was found.
func (l *Library) ApplyCover(albumID int64, artist, title, mbid, dst string) (bool, error) {
	la, ok := l.st.LibraryMatch(artist, title, mbid)
	if !ok {
		return false, nil
	}
	img, err := CoverImage(la)
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, err
	}
	tmp := dst + ".part"
	if err := os.WriteFile(tmp, img, 0o644); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return false, err
	}
	return true, l.st.SetAlbumImage(albumID, filepath.Base(dst), "library")
}

// ApplyAll gives every album with a library match its library cover
// (replacing remote artwork), reporting progress.
func (l *Library) ApplyAll(ctx context.Context, pathFor func(id int64) string, progress Progress) (int64, error) {
	albums, err := l.st.AlbumsForLibrary()
	if err != nil {
		return 0, err
	}
	var applied, failed int64
	for i, a := range albums {
		if ctx.Err() != nil {
			return applied, ctx.Err()
		}
		ok, err := l.ApplyCover(a.ID, a.ArtistName, a.Name, a.MBID, pathFor(a.ID))
		if err != nil {
			failed++
			log.Printf("library cover for %s – %s: %v", a.ArtistName, a.Name, err)
		} else if ok {
			applied++
		}
		if progress != nil && (i%100 == 0 || i == len(albums)-1) {
			progress(fmt.Sprintf("matching covers: %d of %d albums, %d library covers", i+1, len(albums), applied), int64(i+1), 0, applied)
		}
	}
	if progress != nil {
		msg := fmt.Sprintf("%d albums got a cover from your library", applied)
		if failed > 0 {
			msg += fmt.Sprintf(" (%d unreadable images)", failed)
		}
		progress(msg, int64(len(albums)), 0, applied)
	}
	return applied, nil
}

// Run scans the library and applies covers, recorded as a job so it shows
// up next to imports. pathFor maps an album id to its cache file.
func (l *Library) Run(ctx context.Context, pathFor func(id int64) string) error {
	return l.run(ctx, pathFor, true)
}

// Apply matches covers for albums without one, without rescanning (used
// after imports, when many new albums appear at once).
func (l *Library) Apply(ctx context.Context, pathFor func(id int64) string) error {
	return l.run(ctx, pathFor, false)
}

func (l *Library) run(ctx context.Context, pathFor func(id int64) string, scan bool) error {
	if len(l.Roots()) == 0 {
		return errors.New("no library folders configured")
	}
	id, err := l.st.CreateJob("library", `{"file":"`+strings.Join(l.Roots(), ", ")+`"}`)
	if err != nil {
		return err
	}
	var covers int64
	report := func(msg string, scanned, changed, c int64) {
		covers = c
		l.st.UpdateJob(id, c, 0, 0, msg)
	}
	if scan {
		err = l.Scan(ctx, report)
	}
	if err == nil {
		l.mu.Lock()
		_, err = l.ApplyAll(ctx, pathFor, report)
		l.mu.Unlock()
	}
	switch {
	case ctx.Err() != nil:
		l.st.FinishJob(id, "cancelled", "cancelled")
	case err != nil:
		l.st.FinishJob(id, "failed", err.Error())
	default:
		albums, files, emb := l.st.LibraryCount()
		l.st.FinishJob(id, "done", fmt.Sprintf("%d library albums (%d cover files, %d embedded); %d newly matched albums", albums, files, emb, covers))
	}
	return err
}
