package video

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"time"
)

// Export raw records from one SQLite snapshot. The display catalogue can
// combine IDs and metadata across lists, which would change reimport keys.
func (v *Module) backup(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := v.st.DB().QueryContext(r.Context(), catalogSQL+" ORDER BY id", uid, uid, uid, uid)
	if err != nil {
		problem(w, err)
		return
	}
	defer rows.Close()

	files := map[string]*bytes.Buffer{"watched-history": new(bytes.Buffer)}
	remaining := maxExpanded
	for rows.Next() {
		var row record
		var raw []byte
		var item exportRow
		if err := rows.Scan(&row.source, &row.id, &row.at, &row.key, &raw, &row.list, &row.rating, &row.progress); err != nil {
			problem(w, err)
			return
		}
		if err := json.Unmarshal(raw, &item.Media); err != nil {
			problem(w, err)
			return
		}
		at := time.Unix(row.at, 0).UTC()
		file := "watched-history"
		switch row.source {
		case "tracking":
			file, item.State = "diary-tracking", row.list
		case "history":
			item.WatchedAt = at
		case "progress":
			file, item.Paused, item.Progress = "watched-playback", at, &row.progress
		case "library":
			file = row.list + "-" + item.event(0, 0).Kind + "s"
			switch row.list {
			case "watchlist":
				file, item.Listed = "lists-watchlist", at
			case "ratings":
				item.Rated, item.Rating = at, row.rating
			case "collection":
				item.Collected = at
			}
		}
		buf := files[file]
		if buf == nil {
			buf = new(bytes.Buffer)
			files[file] = buf
		}
		start := buf.Len()
		if start == 0 {
			buf.WriteByte('[')
		} else {
			buf.WriteByte(',')
		}
		if err := json.NewEncoder(buf).Encode(item); err != nil {
			problem(w, err)
			return
		}
		remaining -= buf.Len() - start
		if remaining < len(files) {
			fail(w, 413, "Library exceeds the 64 MiB import limit")
			return
		}
	}
	if err := rows.Err(); err != nil {
		problem(w, err)
		return
	}
	var data bytes.Buffer
	archive := zip.NewWriter(&data)
	for name, buf := range files {
		if buf.Len() == 0 {
			buf.WriteByte('[')
		}
		buf.WriteByte(']')
		member, err := archive.Create(name + ".json")
		if err != nil {
			problem(w, err)
			return
		}
		if _, err = buf.WriteTo(member); err != nil {
			problem(w, err)
			return
		}
	}
	if err := archive.Close(); err != nil {
		problem(w, err)
		return
	}
	if data.Len() > maxUpload {
		fail(w, 413, "ZIP exceeds the 32 MiB import limit")
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="video-library.zip"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Write(data.Bytes())
}
