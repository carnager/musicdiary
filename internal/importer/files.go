package importer

import (
	"archive/zip"
	"bufio"
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/lb"
	"musicdiary/internal/store"
)

// importFile detects the format of an export and imports it. Supported:
//   - ListenBrainz export ZIP (listens/*.jsonl or listens.json, feedback.jsonl)
//   - ListenBrainz listens as JSON array or JSON lines
//   - Last.fm CSV exports (lastfm.ghan.nl format with uts column, or the
//     classic artist,album,track,date format)
//   - Rockbox/.scrobbler.log (AUDIOSCROBBLER/1.1)
func importFile(j *job, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	head = head[:n]
	f.Seek(0, io.SeekStart)
	switch {
	case bytes.HasPrefix(head, []byte("PK")):
		st, _ := f.Stat()
		zr, err := zip.NewReader(f, st.Size())
		if err != nil {
			return err
		}
		return importZip(j, zr)
	default:
		return importStream(j, f, "")
	}
}

const (
	maxZipFiles      = 2000
	maxZipBytes      = 2 << 30 // 2 GiB total uncompressed archive data
	maxFeedbackBytes = 64 << 20
)

type budgetReader struct {
	r   io.Reader
	rem *int64
}

func (b *budgetReader) Read(p []byte) (int, error) {
	if *b.rem <= 0 {
		return 0, fmt.Errorf("archive exceeds maximum uncompressed size")
	}
	if int64(len(p)) > *b.rem {
		p = p[:*b.rem]
	}
	n, err := b.r.Read(p)
	*b.rem -= int64(n)
	return n, err
}

func importZip(j *job, zr *zip.Reader) error {
	if len(zr.File) > maxZipFiles {
		return fmt.Errorf("archive contains too many files (%d)", len(zr.File))
	}
	files := append([]*zip.File(nil), zr.File...)
	sort.Slice(files, func(a, b int) bool { return files[a].Name < files[b].Name })
	budget := int64(maxZipBytes)
	var feedback []*zip.File
	found := false
	for _, zf := range files {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		name := strings.ToLower(zf.Name)
		if zf.FileInfo().IsDir() {
			continue
		}
		if strings.Contains(path.Base(name), "feedback") {
			feedback = append(feedback, zf)
			continue
		}
		if !(strings.HasSuffix(name, ".jsonl") || strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".csv") || strings.HasSuffix(name, ".log")) {
			continue
		}
		if strings.Contains(name, "user.json") || strings.Contains(name, "pins") || strings.Contains(name, "playlist") {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		j.progress("reading " + zf.Name)
		err = importStream(j, &budgetReader{r: rc, rem: &budget}, zf.Name)
		rc.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", zf.Name, err)
		}
		found = true
	}
	if err := j.flush(); err != nil {
		return err
	}
	for _, zf := range feedback {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		rc, err := zf.Open()
		if err != nil {
			return err
		}
		j.progress("reading " + zf.Name)
		err = importFeedback(j, &budgetReader{r: rc, rem: &budget})
		rc.Close()
		if err != nil {
			return err
		}
		found = true
	}
	if !found {
		return fmt.Errorf("no listens found in archive")
	}
	return j.resolvePendingLoves()
}

func importStream(j *job, r io.Reader, name string) error {
	br := bufio.NewReaderSize(r, 1<<20)
	head, _ := br.Peek(64)
	trimmed := bytes.TrimLeft(head, " \t\r\n\xef\xbb\xbf")
	switch {
	case bytes.HasPrefix(trimmed, []byte("#AUDIOSCROBBLER")):
		return importScrobblerLog(j, br)
	case bytes.HasPrefix(trimmed, []byte("[")):
		dec := json.NewDecoder(br)
		if _, err := dec.Token(); err != nil {
			return err
		}
		for dec.More() {
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			var l lb.Listen
			if err := dec.Decode(&l); err != nil {
				return err
			}
			if err := j.add(l.ToInput("listenbrainz")); err != nil {
				return err
			}
		}
		return nil
	case bytes.HasPrefix(trimmed, []byte("{")):
		sc := bufio.NewScanner(br)
		sc.Buffer(make([]byte, 1<<20), 16<<20)
		for sc.Scan() {
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			line := bytes.TrimSpace(sc.Bytes())
			if len(line) == 0 {
				continue
			}
			var l lb.Listen
			if err := json.Unmarshal(line, &l); err != nil {
				j.skipped++
				continue
			}
			if err := j.add(l.ToInput("listenbrainz")); err != nil {
				return err
			}
		}
		return sc.Err()
	default:
		return importCSV(j, br)
	}
}

func importFeedback(j *job, r io.Reader) error {
	br := bufio.NewReader(io.LimitReader(r, maxFeedbackBytes))
	head, _ := br.Peek(64)
	trimmed := bytes.TrimLeft(head, " \t\r\n\xef\xbb\xbf")
	if bytes.HasPrefix(trimmed, []byte("[")) {
		dec := json.NewDecoder(br)
		if _, err := dec.Token(); err != nil {
			return err
		}
		for dec.More() {
			if j.ctx.Err() != nil {
				return j.ctx.Err()
			}
			var f lb.Feedback
			if err := dec.Decode(&f); err != nil {
				return err
			}
			j.loveFeedback(f)
		}
		return nil
	}
	sc := bufio.NewScanner(br)
	sc.Buffer(make([]byte, 1<<20), 16<<20)
	for sc.Scan() {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		var f lb.Feedback
		if json.Unmarshal(sc.Bytes(), &f) == nil {
			j.loveFeedback(f)
		}
	}
	return sc.Err()
}

func importCSV(j *job, r io.Reader) error {
	cr := csv.NewReader(r)
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	first, err := cr.Read()
	if err != nil {
		return err
	}
	col := map[string]int{}
	for i, h := range first {
		col[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(h, "\ufeff")))] = i
	}
	get := func(rec []string, names ...string) string {
		for _, n := range names {
			if i, ok := col[n]; ok && i < len(rec) {
				return rec[i]
			}
		}
		return ""
	}
	_, hasArtist := col["artist"]
	if !hasArtist {
		// Headerless classic format: artist, album, track, date
		col = map[string]int{"artist": 0, "album": 1, "track": 2, "date": 3}
		if err := j.add(csvListen(first, get)); err != nil {
			return err
		}
	}
	for {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		rec, err := cr.Read()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			j.skipped++
			continue
		}
		if err := j.add(csvListen(rec, get)); err != nil {
			return err
		}
	}
}

func csvListen(rec []string, get func([]string, ...string) string) store.ListenInput {
	in := store.ListenInput{
		Artist:        get(rec, "artist", "artist_name"),
		Album:         get(rec, "album", "album_name", "release_name"),
		Track:         get(rec, "track", "track_name", "title", "name"),
		ArtistMBID:    get(rec, "artist_mbid"),
		ReleaseMBID:   get(rec, "album_mbid", "release_mbid"),
		RecordingMBID: get(rec, "track_mbid", "recording_mbid"),
		Source:        "lastfm",
		Client:        "file import",
	}
	if uts := get(rec, "uts", "timestamp", "listened_at"); uts != "" {
		n, _ := strconv.ParseFloat(uts, 64)
		if n > 1e11 { // milliseconds
			n /= 1000
		}
		in.ListenedAt = int64(n)
	}
	if in.ListenedAt == 0 {
		in.ListenedAt = parseLooseDate(get(rec, "utc_time", "date", "time"))
	}
	return in
}

func parseLooseDate(s string) int64 {
	s = strings.TrimSpace(s)
	for _, layout := range []string{"02 Jan 2006 15:04", "2 Jan 2006 15:04", "02 Jan 2006, 15:04", "2 Jan 2006, 15:04", time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02 15:04"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.Unix()
		}
	}
	return 0
}

// importScrobblerLog reads the Audioscrobbler portable log format:
// ARTIST \t ALBUM \t TITLE \t TRACKNUM \t LENGTH \t RATING \t TIMESTAMP \t MBID
func importScrobblerLog(j *job, r io.Reader) error {
	sc := bufio.NewScanner(r)
	utc := false
	for sc.Scan() {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		line := sc.Text()
		if strings.HasPrefix(line, "#") {
			if strings.Contains(line, "#TZ/UTC") {
				utc = true
			}
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) < 7 || f[5] == "S" {
			if len(f) >= 7 {
				j.skipped++
			}
			continue
		}
		ts, _ := strconv.ParseInt(f[6], 10, 64)
		if !utc {
			// timestamps are local time expressed as unix seconds
			t := time.Unix(ts, 0).UTC()
			ts = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, j.m.st.UserLocation(j.userID)).Unix()
		}
		dur, _ := strconv.ParseInt(f[4], 10, 64)
		in := store.ListenInput{ListenedAt: ts, Artist: f[0], Album: f[1], Track: f[2], DurationMs: dur * 1000, Source: "scrobbler.log", Client: "scrobbler.log"}
		if len(f) > 7 {
			in.RecordingMBID = f[7]
		}
		if err := j.add(in); err != nil {
			return err
		}
	}
	return sc.Err()
}
