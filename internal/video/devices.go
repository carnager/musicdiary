package video

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

// Device credentials grant video sync access only. They are never accepted
// by the music API or the web account endpoints.
const deviceSchema = `
 CREATE TABLE IF NOT EXISTS video_devices (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  user_id INTEGER REFERENCES users(id) ON DELETE CASCADE,
  client TEXT NOT NULL, created_at INTEGER NOT NULL,
  user_code TEXT UNIQUE, device_code BLOB UNIQUE,
  access BLOB UNIQUE, refresh BLOB UNIQUE, expires_at INTEGER NOT NULL
 );
 CREATE TABLE IF NOT EXISTS video_library_grants (
  device_id INTEGER PRIMARY KEY REFERENCES video_devices(id) ON DELETE CASCADE
 );
`

func digest(s string) []byte { sum := sha256.Sum256([]byte(s)); return sum[:] }

func (v *Module) code(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Client string `json:"client_id"`
	}
	if !decode(w, r, &in) {
		return
	}
	if strings.TrimSpace(in.Client) == "" || len(in.Client) > 128 {
		fail(w, 400, "Invalid client_id")
		return
	}
	code, user := store.RandomHex(32), strings.ToUpper(store.RandomHex(5))
	now := time.Now().Unix()
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		if _, err := tx.Exec("DELETE FROM video_devices WHERE access IS NULL AND expires_at<=?", now); err != nil {
			return err
		}
		res, err := tx.Exec(`INSERT INTO video_devices(client,created_at,user_code,device_code,expires_at)
    SELECT ?,?,?,?,? WHERE (SELECT count(*) FROM video_devices WHERE access IS NULL)<256`, in.Client, now, user, digest(code), now+600)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return sql.ErrNoRows
		}
		return nil
	})
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 429, "Too many pending devices")
		return
	}
	if err != nil {
		problem(w, err)
		return
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	respond(w, 200, map[string]any{"device_code": code, "user_code": user, "verification_url": scheme + "://" + r.Host + "/video/devices", "expires_in": 600, "interval": 5})
}

func (v *Module) authorize(w http.ResponseWriter, r *http.Request, uid int64) {
	var in struct {
		Code    string `json:"user_code"`
		Library bool   `json:"library"`
	}
	if !decode(w, r, &in) {
		return
	}
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		var id int64
		err := tx.QueryRow(`UPDATE video_devices SET user_id=?,user_code=NULL WHERE user_code=? AND user_id IS NULL AND expires_at>? RETURNING id`, uid, strings.ToUpper(strings.TrimSpace(in.Code)), time.Now().Unix()).Scan(&id)
		if err == nil && in.Library {
			_, err = tx.Exec("INSERT INTO video_library_grants(device_id) VALUES(?)", id)
		}
		return err
	})
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 400, "Code is invalid or expired")
		return
	}
	if err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}

var pending = errors.New("authorization_pending")

func (v *Module) exchange(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code    string `json:"code"`
		Client  string `json:"client_id"`
		Refresh string `json:"refresh_token"`
		Grant   string `json:"grant_type"`
	}
	if !decode(w, r, &in) {
		return
	}
	refresh := r.URL.Path == "/trakt/oauth/token"
	if (refresh && (in.Refresh == "" || in.Grant != "refresh_token")) || (!refresh && in.Code == "") {
		fail(w, 400, "Invalid grant")
		return
	}
	now := time.Now().Unix()
	const lifetime = 90 * 86400
	access, next := store.RandomHex(32), store.RandomHex(32)
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		var id int64
		if refresh {
			if err := tx.QueryRow("SELECT id FROM video_devices WHERE client=? AND refresh=?", in.Client, digest(in.Refresh)).Scan(&id); err != nil {
				return err
			}
		} else {
			var approved bool
			err := tx.QueryRow("SELECT id,user_id IS NOT NULL FROM video_devices WHERE client=? AND device_code=? AND expires_at>?", in.Client, digest(in.Code), now).Scan(&id, &approved)
			if err != nil {
				return err
			}
			if !approved {
				return pending
			}
		}
		_, err := tx.Exec("UPDATE video_devices SET access=?,refresh=?,device_code=NULL,expires_at=? WHERE id=?", digest(access), digest(next), now+lifetime, id)
		return err
	})
	if errors.Is(err, pending) {
		fail(w, 400, pending.Error())
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		fail(w, 401, "Invalid or expired grant")
		return
	}
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, map[string]any{"access_token": access, "refresh_token": next, "created_at": now, "expires_in": lifetime, "token_type": "bearer"})
}

type deviceIDKey struct{}

func (v *Module) bearer(h diary.Handler) http.HandlerFunc        { return v.deviceAuth(h, false) }
func (v *Module) libraryBearer(h diary.Handler) http.HandlerFunc { return v.deviceAuth(h, true) }
func (v *Module) deviceAuth(h diary.Handler, library bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, tok, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") || len(tok) != 64 {
			fail(w, 401, "Video token required")
			return
		}
		var uid, deviceID int64
		var granted bool
		err := v.st.DB().QueryRowContext(r.Context(), "SELECT user_id,id,id IN (SELECT device_id FROM video_library_grants) FROM video_devices WHERE access=? AND expires_at>?", digest(tok), time.Now().Unix()).Scan(&uid, &deviceID, &granted)
		if errors.Is(err, sql.ErrNoRows) {
			fail(w, 401, "Invalid or expired token")
			return
		}
		if err != nil {
			problem(w, err)
			return
		}
		if library && !granted {
			fail(w, 403, "Pair again with library access enabled")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), deviceIDKey{}, deviceID)), uid)
	}
}

func (v *Module) devices(w http.ResponseWriter, r *http.Request, uid int64) {
	rows, err := v.st.DB().QueryContext(r.Context(), `SELECT id,client,created_at,id IN (SELECT device_id FROM video_library_grants) FROM video_devices WHERE user_id=? AND (access IS NOT NULL OR expires_at>?) ORDER BY id DESC`, uid, time.Now().Unix())
	if err != nil {
		problem(w, err)
		return
	}
	defer rows.Close()
	type device struct {
		Library bool   `json:"library"`
		ID      int64  `json:"id"`
		Client  string `json:"client_id"`
		Created int64  `json:"created_at"`
	}
	out := []device{}
	for rows.Next() {
		var d device
		if err := rows.Scan(&d.ID, &d.Client, &d.Created, &d.Library); err != nil {
			problem(w, err)
			return
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, out)
}

func (v *Module) revoke(w http.ResponseWriter, r *http.Request, uid int64) {
	v.deleteByID(w, r, uid, "DELETE FROM video_devices WHERE user_id=? AND id=?")
}

func (v *Module) userSettings(w http.ResponseWriter, r *http.Request, uid int64) {
	u, err := v.st.UserByID(uid)
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, map[string]any{"user": map[string]any{"username": u.Username, "ids": map[string]int64{"trakt": uid}}})
}
