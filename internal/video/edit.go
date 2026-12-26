package video

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// maxEdits bounds one bulk change, which holds the write lock.
const maxEdits = 5000

var occupied = errors.New("This title already has a watch at that time")

type watchEdit struct {
	ID int64     `json:"id"`
	At time.Time `json:"watched_at"`
}

// moveWatches changes the time of several watches. Either all of them move
// or none do.
func (v *Module) moveWatches(ctx context.Context, uid int64, edits []watchEdit) error {
	latest := time.Now().Unix() + 300
	times := make(map[int64]int64, len(edits))
	for _, e := range edits {
		at := e.At.Unix()
		if e.At.IsZero() || at < 1 || at > latest {
			return invalid
		}
		times[e.ID] = at
	}
	return v.st.Write(ctx, func(tx *sql.Tx) error {
		c, err := v.catalog(ctx, uid, tx)
		if err != nil {
			return err
		}
		type slot struct {
			title *title
			at    int64
		}
		taken := map[slot]bool{}
		for id, at := range times {
			row := c.byRef["history/"+strconv.FormatInt(id, 10)]
			if row == nil {
				return sql.ErrNoRows
			}
			// Provider aliases of one title have different keys, so the
			// table's own constraint can't catch every repeated watch.
			for _, h := range row.title.history {
				if _, moving := times[h.id]; !moving && h.at == at {
					return occupied
				}
			}
			if taken[slot{row.title, at}] {
				return occupied
			}
			taken[slot{row.title, at}] = true
			// Park the row on a time no watch can have. Watches of one title
			// can then shift onto each other's old times.
			if _, err := tx.Exec("UPDATE video_history SET watched_at=? WHERE user_id=? AND id=?", -id, uid, id); err != nil {
				return err
			}
		}
		for id, at := range times {
			if _, err := tx.Exec("UPDATE video_history SET watched_at=? WHERE user_id=? AND id=?", at, uid, id); err != nil {
				return err
			}
		}
		return nil
	})
}

func (v *Module) editWatch(w http.ResponseWriter, r *http.Request, uid int64) {
	var edit watchEdit
	if !decode(w, r, &edit) {
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		problem(w, sql.ErrNoRows)
		return
	}
	edit.ID = id
	v.saveMoves(w, r, uid, []watchEdit{edit})
}

func (v *Module) editWatches(w http.ResponseWriter, r *http.Request, uid int64) {
	var edits []watchEdit
	if !decode(w, r, &edits) {
		return
	}
	if len(edits) == 0 || len(edits) > maxEdits {
		fail(w, 400, "Expected 1 to 5000 watches")
		return
	}
	v.saveMoves(w, r, uid, edits)
}

func (v *Module) saveMoves(w http.ResponseWriter, r *http.Request, uid int64, edits []watchEdit) {
	if err := v.moveWatches(r.Context(), uid, edits); err != nil {
		problem(w, err)
		return
	}
	w.WriteHeader(204)
}

func (v *Module) deleteWatches(w http.ResponseWriter, r *http.Request, uid int64) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if !decode(w, r, &body) {
		return
	}
	if len(body.IDs) == 0 || len(body.IDs) > maxEdits {
		fail(w, 400, "Expected 1 to 5000 watches")
		return
	}
	var total int64
	err := v.st.Write(r.Context(), func(tx *sql.Tx) error {
		for _, id := range body.IDs {
			res, err := tx.Exec("DELETE FROM video_history WHERE user_id=? AND id=?", uid, id)
			if err != nil {
				return err
			}
			n, _ := res.RowsAffected()
			total += n
		}
		return nil
	})
	if err != nil {
		problem(w, err)
		return
	}
	respond(w, 200, map[string]int64{"deleted": total})
}
