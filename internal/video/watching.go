package video

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// A resume point alone is never live. Only a paired device's start event
// creates this reference, and deleting the position or device removes it.
type watching struct {
	Title    string   `json:"title"`
	Detail   string   `json:"detail,omitempty"`
	Kind     string   `json:"kind"`
	Image    string   `json:"image,omitempty"`
	ID       int64    `json:"id,omitempty"`
	Progress *float64 `json:"progress,omitempty"`
}

func (v *Module) currentWatch(ctx context.Context, uid int64, public bool) (*watching, string, error) {
	var id, updated int64
	var data []byte
	var progress float64
	err := v.st.DB().QueryRowContext(ctx, `SELECT p.id,p.updated_at,p.media,p.progress
 FROM video_watching w JOIN video_progress p ON p.id=w.progress_id AND p.user_id=w.user_id
 WHERE w.user_id=? AND (?=0 OR EXISTS (SELECT 1 FROM video_public_live WHERE user_id=w.user_id))`,
		uid, public).Scan(&id, &updated, &data, &progress)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	var media Media
	if err := json.Unmarshal(data, &media); err != nil {
		return nil, "", err
	}

	// Some players only report start and stop. Allow a full viewing session,
	// but bound the lifetime if the player exits without sending a stop.
	timeout := 3 * time.Hour
	if media.Episode != nil {
		timeout = 90 * time.Minute
	}
	if time.Since(time.Unix(updated, 0)) >= timeout {
		return nil, "", nil
	}

	e := media.event(id, updated)
	out := &watching{Title: e.Title, Detail: e.Detail, Kind: e.Kind}
	if !public {
		out.ID, out.Progress = id, &progress
		return out, "", nil
	}

	out.Title = media.publicTitle()
	// Only use playback metadata and cached provider responses for visitors.
	provider := v.provider(uid)
	provider.cacheOnly = true
	d, err := provider.resolve(ctx, "", media)
	if err != nil {
		return out, "", nil
	}
	if d.Title != "" {
		out.Title = (Item{Title: d.Title, Year: d.Year}).label()
	}
	if d.Episode != "" {
		out.Detail = d.Episode
	}
	file := provider.posterFile(d.Image)
	if file != "" {
		out.Image = "poster"
	}
	return out, file, nil
}

func (v *Module) nowWatching(w http.ResponseWriter, r *http.Request, uid int64) {
	item, _, err := v.currentWatch(r.Context(), uid, false)
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, item)
}

func (v *Module) publicWatching(w http.ResponseWriter, r *http.Request) {
	u := v.PublicUser(r.PathValue("user"))
	if u == nil {
		problem(w, sql.ErrNoRows)
		return
	}
	item, file, err := v.currentWatch(r.Context(), u.ID, true)
	if err != nil {
		problem(w, err)
		return
	}
	if r.PathValue("art") != "" {
		w.Header().Set("Cache-Control", "no-store")
		if file == "" || r.PathValue("art") != "poster" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "image/jpeg")
		http.ServeFile(w, r, file)
		return
	}
	respond(w, 200, item)
}
