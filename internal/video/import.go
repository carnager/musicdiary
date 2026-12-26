package video

import (
	"archive/zip"
	"bytes"
	"cmp"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const maxUpload = 32 << 20
const maxExpanded = 64 << 20

// Match individual events only. The watched-movies and watched-shows
// summaries would double count watches and lose their timestamps.
var exportFile = regexp.MustCompile(`^(diary-tracking|watched-history|watched-playback|lists-watchlist|ratings-(?:movies|shows|episodes)|collection-(?:movies|episodes))(?:-[0-9]+)?\.json$`)

type exportRow struct {
	State string `json:"state,omitempty"`
	Watch
	Progress  *float64  `json:"progress,omitzero"`
	Paused    time.Time `json:"paused_at,omitzero"`
	Listed    time.Time `json:"listed_at,omitzero"`
	Rated     time.Time `json:"rated_at,omitzero"`
	Collected time.Time `json:"collected_at,omitzero"`
	Rating    int       `json:"rating,omitzero"`
}

func (v *Module) importFile(w http.ResponseWriter, r *http.Request, uid int64) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxUpload))
	if err != nil {
		fail(w, 413, "Choose a ZIP or JSON file up to 32 MiB")
		return
	}
	counts := map[string]int64{"movies": 0, "episodes": 0, "progress": 0, "watchlist": 0, "ratings": 0, "collection": 0, "skipped": 0}
	var files []*zip.File
	if bytes.HasPrefix(data, []byte("PK")) {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil || len(z.File) > 10000 {
			fail(w, 400, "Invalid or oversized ZIP archive")
			return
		}
		var remaining uint64 = maxExpanded
		for _, f := range z.File {
			if !f.Mode().IsRegular() || !exportFile.MatchString(path.Base(f.Name)) {
				continue
			}
			if f.UncompressedSize64 > remaining {
				fail(w, 413, "Trakt files exceed 64 MiB uncompressed")
				return
			}
			remaining -= f.UncompressedSize64
			files = append(files, f)
		}
		if len(files) == 0 {
			fail(w, 400, "No Trakt history, playback, watchlist, ratings or collection files found")
			return
		}
	}
	// "watched-history" sorts before "watched-playback", so completions
	// always take precedence over older resume points.
	slices.SortStableFunc(files, func(a, b *zip.File) int {
		return cmp.Compare(path.Base(a.Name), path.Base(b.Name))
	})
	var filename string
	err = v.st.Write(r.Context(), func(tx *sql.Tx) error {
		if len(files) == 0 {
			filename = "history JSON"
			return importRows(tx, uid, bytes.NewReader(data), "watched-history", counts)
		}
		// No archive members are extracted to disk. A bad page rolls back
		// all earlier pages, including resume points and personal lists.
		for _, f := range files {
			if err := r.Context().Err(); err != nil {
				return err
			}
			filename = path.Base(f.Name)
			stream, err := f.Open()
			if err != nil {
				return invalid
			}
			kind := exportFile.FindStringSubmatch(filename)[1]
			err = importRows(tx, uid, io.LimitReader(stream, int64(f.UncompressedSize64)+1), kind, counts)
			stream.Close()
			if err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, invalid) {
		fail(w, 400, fmt.Sprintf("Invalid entry or damaged data in %s. Nothing was imported.", filename))
		return
	}
	if err != nil {
		problem(w, err)
		return
	}
	v.WakeNames(uid)
	respond(w, 201, counts)
}

func importRows(tx *sql.Tx, uid int64, reader io.Reader, kind string, counts map[string]int64) error {
	d := json.NewDecoder(reader)
	if first, err := d.Token(); err != nil || first != json.Delim('[') {
		return invalid
	}
	for d.More() {
		var row exportRow
		if err := d.Decode(&row); err != nil {
			return invalid
		}
		if row.Type != "" && row.Type != "movie" && row.Type != "episode" && row.Type != "show" {
			counts["skipped"]++
			continue
		}
		if kind == "watched-history" {
			if row.WatchedAt.IsZero() {
				return invalid
			}
			before := counts["movies"] + counts["episodes"]
			if _, _, err := row.identity(); err != nil {
				return err
			}
			if err := addWatch(tx, uid, row.Watch, counts); err != nil {
				return err
			}
			if counts["movies"]+counts["episodes"] == before {
				counts["skipped"]++
			}
			continue
		}
		list, added, err := row.save(tx, uid, kind)
		if err != nil {
			return err
		}
		if added {
			counts[list]++
		} else {
			counts["skipped"]++
		}
	}
	if end, err := d.Token(); err != nil || end != json.Delim(']') || d.Decode(new(any)) != io.EOF {
		return invalid
	}
	return nil
}

func (row exportRow) save(tx *sql.Tx, uid int64, kind string) (string, bool, error) {
	if kind == "diary-tracking" {
		added, err := insertTracking(tx, uid, row.Media, row.State)
		return "tracking", added, err
	}
	list, at := "", row.Listed
	switch {
	case kind == "watched-playback":
		list, at = "progress", row.Paused
		if row.Progress == nil || *row.Progress < 0 || *row.Progress > 100 {
			return "", false, invalid
		}
	case strings.HasPrefix(kind, "ratings-"):
		list, at = "ratings", row.Rated
		if row.Rating < 1 || row.Rating > 10 {
			return "", false, invalid
		}
	case strings.HasPrefix(kind, "collection-"):
		list, at = "collection", row.Collected
	default:
		list = "watchlist"
	}
	if at.IsZero() {
		return "", false, invalid
	}
	mediaKind, key, err := row.libraryIdentity()
	if err != nil || ((list == "progress" || list == "collection") && mediaKind == "show") {
		return "", false, invalid
	}
	data, err := json.Marshal(row.Media)
	if err != nil {
		return "", false, err
	}
	var res sql.Result
	if list == "progress" {
		// Preserve live positions. Do not revive a title finished since this pause.
		res, err = tx.Exec(`INSERT INTO video_progress(user_id,media_key,media,progress,updated_at)
    SELECT ?,?,?,?,? WHERE NOT EXISTS (
      SELECT 1 FROM video_history WHERE user_id=? AND media_key=? AND watched_at>=?
    ) ON CONFLICT(user_id,media_key) DO NOTHING`, uid, key, string(data), *row.Progress, at.Unix(), uid, key, at.Unix())
	} else {
		res, err = tx.Exec(`INSERT INTO video_library(user_id,list,media_key,media,added_at,rating)
   VALUES(?,?,?,?,?,?) ON CONFLICT(user_id,list,media_key) DO NOTHING`, uid, list, key, string(data), at.Unix(), row.Rating)
	}
	if err != nil {
		return "", false, err
	}
	n, err := res.RowsAffected()
	return list, n > 0, err
}
