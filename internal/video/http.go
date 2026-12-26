package video

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/diary"
)

func (v *Module) Routes(m *http.ServeMux, account diary.Account) {
	m.HandleFunc("GET /api/video/now-watching", account(v.nowWatching))
	m.HandleFunc("GET /api/video/public/{user}/now-watching", v.publicWatching)
	m.HandleFunc("GET /api/video/public/{user}/now-watching/{art}", v.publicWatching)
	m.HandleFunc("GET /api/video/public/{user}", v.publicHistory)
	m.HandleFunc("GET /api/video/public/{user}/poster/{id}", v.publicPoster)
	m.HandleFunc("GET /api/video/tracking", account(v.tracking))
	m.HandleFunc("PUT /api/video/tracking/{source}/{id}", account(v.setTracking))
	m.HandleFunc("GET /api/video/preferences", account(v.preferences))
	m.HandleFunc("PUT /api/video/preferences", account(v.preferences))
	m.HandleFunc("GET /api/video/calendar", account(v.calendar))
	m.HandleFunc("GET /api/video/guide/{source}/{id}", account(v.guide))
	m.HandleFunc("GET /api/video/home", account(v.home))
	m.HandleFunc("GET /api/video/titles", account(v.titles))
	m.HandleFunc("GET /api/video/backup", account(v.backup))
	m.HandleFunc("POST /api/video/import", account(v.importFile))
	m.HandleFunc("GET /api/video/library/{list}", account(v.library))
	m.HandleFunc("PUT /api/video/library/{list}", account(v.editLibrary))
	m.HandleFunc("DELETE /api/video/library/{list}", account(v.editLibrary))
	m.HandleFunc("GET /api/video/title/{source}/{id}", account(v.titleInfo))
	m.HandleFunc("POST /api/video/finish/{source}/{id}", account(v.finish))
	m.HandleFunc("PATCH /api/video/history/{id}", account(v.editWatch))
	m.HandleFunc("GET /api/video/stats", account(v.stats))
	m.HandleFunc("GET /trakt/users/me/stats", v.libraryBearer(v.stats))
	m.HandleFunc("GET /api/video/tmdb/{source}/{id}", account(v.metadata))
	m.HandleFunc("GET /api/video/poster/{name}", account(v.poster))
	m.HandleFunc("GET /api/video/search", account(v.search))
	m.HandleFunc("GET /api/video/history", account(v.export))
	m.HandleFunc("POST /api/video/history", account(v.add))
	m.HandleFunc("DELETE /api/video/history/{id}", account(v.deleteWatch))
	m.HandleFunc("GET /api/video/progress", account(v.progress))
	m.HandleFunc("DELETE /api/video/progress/{id}", account(func(w http.ResponseWriter, r *http.Request, uid int64) {
		v.deleteByID(w, r, uid, "DELETE FROM video_progress WHERE user_id=? AND id=?")
	}))
	m.HandleFunc("GET /api/video/devices", account(v.devices))
	m.HandleFunc("POST /api/video/devices", account(v.authorize))
	m.HandleFunc("DELETE /api/video/devices/{id}", account(v.revoke))
	m.HandleFunc("POST /trakt/oauth/device/code", v.code)
	m.HandleFunc("POST /trakt/oauth/device/token", v.exchange)
	m.HandleFunc("POST /trakt/oauth/token", v.exchange)
	m.HandleFunc("POST /trakt/scrobble/{action}", v.bearer(v.play))
	m.HandleFunc("GET /trakt/sync/history", v.bearer(v.listHistory))
	m.HandleFunc("GET /trakt/sync/history/{kind}", v.bearer(v.listHistory))
	m.HandleFunc("POST /trakt/sync/history", v.bearer(v.syncHistory))
	m.HandleFunc("POST /trakt/sync/history/remove", v.bearer(v.syncHistory))
	m.HandleFunc("GET /trakt/sync/playback", v.bearer(v.progress))
	m.HandleFunc("GET /trakt/sync/{list}", v.libraryBearer(v.readSync))
	m.HandleFunc("GET /trakt/sync/{list}/{kind}", v.libraryBearer(v.readSync))
	m.HandleFunc("GET /trakt/users/me/watched/{kind}", v.libraryBearer(v.readSync))
	m.HandleFunc("POST /trakt/sync/{list}", v.libraryBearer(v.syncLibrary))
	m.HandleFunc("POST /trakt/sync/{list}/remove", v.libraryBearer(v.syncLibrary))
	m.HandleFunc("GET /trakt/users/settings", v.libraryBearer(v.userSettings))
}

func respond(w http.ResponseWriter, code int, data any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(data)
}

func fail(w http.ResponseWriter, code int, msg string) {
	respond(w, code, map[string]string{"error": msg})
}

func problem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, invalid):
		fail(w, 400, "Check the title, episode number and watch date")
	case errors.Is(err, duplicate):
		fail(w, 409, err.Error())
	case errors.Is(err, sql.ErrNoRows):
		fail(w, 404, "Not found")
	default:
		log.Printf("video: %v", err)
		fail(w, 500, "Internal server error")
	}
}

func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	var size int64 = 64 << 10
	if r.URL.Path == "/api/video/history" || strings.HasPrefix(r.URL.Path, "/trakt/sync/") {
		size = 16 << 20
	}
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, size))
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		fail(w, 400, "Invalid JSON or request too large")
		return false
	}
	return true
}

func (v *Module) add(w http.ResponseWriter, r *http.Request, uid int64) {
	var rows []Watch
	if !decode(w, r, &rows) {
		return
	}
	if len(rows) == 0 {
		fail(w, 400, "Expected a list of watches")
		return
	}
	for _, row := range rows {
		if row.WatchedAt.IsZero() {
			fail(w, 400, "Each watch needs watched_at")
			return
		}
	}
	action := logWatch
	if r.URL.Query().Get("unwatched") == "1" {
		action = logUnwatched
	}
	counts, err := v.record(r.Context(), uid, rows, action)
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 201, counts)
}

func (v *Module) deleteWatch(w http.ResponseWriter, r *http.Request, uid int64) {
	v.deleteByID(w, r, uid, "DELETE FROM video_history WHERE user_id=? AND id=?")
}

func (v *Module) deleteByID(w http.ResponseWriter, r *http.Request, uid int64, query string) {
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		res, err := tx.Exec(query, uid, r.PathValue("id"))
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}

func (v *Module) play(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Media
		Progress *float64 `json:"progress"`
	}
	if !decode(w, r, &in) {
		return
	}
	action := r.PathValue("action")
	if in.Progress == nil || *in.Progress < 0 || *in.Progress > 100 || (action != "start" && action != "pause" && action != "stop") {
		fail(w, 400, "Expected start, pause or stop and progress from 0 to 100")
		return
	}
	if action == "stop" {
		action = "pause"
		if *in.Progress >= completionPercent {
			action = "scrobble"
		}
	}
	err := v.scrobble(r.Context(), uid, r.Context().Value(deviceIDKey{}).(int64), in.Media, *in.Progress, action)
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 201, struct {
		Media
		Action   string  `json:"action"`
		Progress float64 `json:"progress"`
	}{in.Media, action, *in.Progress})
}

func (v *Module) progress(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := v.st.DB().QueryContext(r.Context(), "SELECT id,media,progress,updated_at FROM video_progress WHERE user_id=? ORDER BY updated_at DESC,id DESC LIMIT 100", uid)
	if err != nil {
		problem(w, err)
		return
	}
	defer rows.Close()
	type position struct {
		Media
		ID       int64     `json:"id"`
		Type     string    `json:"type"`
		Progress float64   `json:"progress"`
		PausedAt time.Time `json:"paused_at"`
		Title    string    `json:"title"`
		Detail   string    `json:"detail"`
	}
	out := []position{}
	for rows.Next() {
		var p position
		var data []byte
		var at int64
		if err := rows.Scan(&p.ID, &data, &p.Progress, &at); err != nil {
			problem(w, err)
			return
		}
		if err := json.Unmarshal(data, &p.Media); err != nil {
			problem(w, err)
			return
		}
		e := p.event(p.ID, at)
		p.Type, p.Title, p.Detail = e.Kind, e.Title, e.Detail
		p.PausedAt = time.Unix(at, 0).UTC()
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, out)
}

func (v *Module) listHistory(w http.ResponseWriter, r *http.Request, uid int64) {
	kind := strings.TrimSuffix(r.PathValue("kind"), "s")
	if kind != "" && kind != "movie" && kind != "episode" {
		fail(w, 400, "Expected movies or episodes")
		return
	}
	page, limit := 1, 10
	params := r.URL.Query()
	if params.Has("page") {
		page, _ = strconv.Atoi(params.Get("page"))
	}
	if params.Has("limit") {
		limit, _ = strconv.Atoi(params.Get("limit"))
	}
	if page < 1 || page > 1000000 || limit < 1 || limit > 1000 {
		fail(w, 400, "Invalid page or limit")
		return
	}
	var total int
	err := v.st.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM video_history WHERE user_id=? AND (?='' OR kind=?)`, uid, kind, kind).Scan(&total)
	if err != nil {
		problem(w, err)
		return
	}
	history, err := v.history(r.Context(), diary.Query{UserID: uid, To: 253402300800, Limit: limit}, kind, (page-1)*limit)
	if err != nil {
		problem(w, err)
		return
	}
	w.Header().Set("X-Pagination-Page", strconv.Itoa(page))
	w.Header().Set("X-Pagination-Limit", strconv.Itoa(limit))
	w.Header().Set("X-Pagination-Item-Count", strconv.Itoa(total))
	w.Header().Set("X-Pagination-Page-Count", strconv.Itoa((total+limit-1)/limit))
	respond(w, 200, history)
}

// Cinnamon sends known episodes directly by provider ID, and groups
// episodes without IDs under a show and season.
func (v *Module) syncHistory(w http.ResponseWriter, r *http.Request, uid int64) {
	var batch syncBatch
	if !decode(w, r, &batch) {
		return
	}
	var rows []Watch
	for _, e := range batch.changes("history") {
		watch := Watch{Media: e.Media}
		if e.At != 0 {
			watch.WatchedAt = time.Unix(e.At, 0)
		}
		rows = append(rows, watch)
	}
	if len(rows) == 0 {
		fail(w, 400, "Expected movies or episodes")
		return
	}
	remove := strings.HasSuffix(r.URL.Path, "/remove")
	action := logWatch
	if remove {
		action = removeWatches
	}
	counts, err := v.record(r.Context(), uid, rows, action)
	if err != nil {
		problem(w, err)
		return
	}
	if remove {
		respond(w, 200, map[string]any{"deleted": counts})
		return
	}
	respond(w, 201, map[string]any{"added": counts})
}

// Export a single snapshot without buffering the full history in memory.
func (v *Module) export(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := v.st.DB().QueryContext(r.Context(), "SELECT id,watched_at,kind,media FROM video_history WHERE user_id=? ORDER BY watched_at DESC,id DESC", uid)
	if err != nil {
		problem(w, err)
		return
	}
	defer rows.Close()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Disposition", `attachment; filename="watch-history.json"`)
	io.WriteString(w, "[")
	enc := json.NewEncoder(w)
	first := true
	for rows.Next() {
		watch, err := scanWatch(rows)
		if err != nil {
			log.Printf("video export: %v", err)
			return
		}
		if !first {
			io.WriteString(w, ",")
		}
		if err := enc.Encode(watch); err != nil {
			return
		}
		first = false
	}
	if err := rows.Err(); err != nil {
		log.Printf("video export: %v", err)
		return
	}
	io.WriteString(w, "]")
}
