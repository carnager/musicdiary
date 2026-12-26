package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

// RelayItem is a listen or edit waiting to be forwarded to another server.
type RelayItem struct {
	ID       int64
	UserID   int64
	Payload  string
	Attempts int
	NextTry  int64
}

// EnqueueRelay stores listens (ListenBrainz JSON) for the relay worker.
func (s *Store) EnqueueRelay(ctx context.Context, userID int64, payloads [][]byte) error {
	if len(payloads) == 0 {
		return nil
	}
	now := time.Now().Unix()
	return s.Write(ctx, func(tx *sql.Tx) error {
		for _, p := range payloads {
			if _, err := tx.Exec(`INSERT INTO relay_queue(user_id,payload,created_at) VALUES(?,?,?)`, userID, string(p), now); err != nil {
				return err
			}
		}
		return nil
	})
}

// DueRelayUsers returns distinct user IDs that currently have due relay items
// and relay enabled.
func (s *Store) DueRelayUsers(ctx context.Context) ([]int64, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT rq.user_id
		FROM relay_queue rq JOIN users u ON u.id=rq.user_id
		WHERE rq.next_try<=? AND u.relay_enabled=1 AND u.relay_token!=''
		ORDER BY rq.user_id`, time.Now().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		out = append(out, uid)
	}
	return out, rows.Err()
}

// DueRelay returns up to limit queued listens for userID that may be tried now.
func (s *Store) DueRelay(ctx context.Context, userID int64, limit int) ([]RelayItem, error) {
	return s.relayItems(ctx, `SELECT id,user_id,payload,attempts,next_try FROM relay_queue WHERE user_id=? AND kind='' AND next_try<=? ORDER BY id LIMIT ?`, userID, time.Now().Unix(), limit)
}

// RelayDone removes forwarded (or permanently rejected) listens.
func (s *Store) RelayDone(ctx context.Context, ids []int64) error {
	return s.relayExec(ctx, `DELETE FROM relay_queue WHERE id IN `, nil, ids)
}

// RelayRetry postpones listens until next.
func (s *Store) RelayRetry(ctx context.Context, ids []int64, next time.Time) error {
	return s.relayExec(ctx, `UPDATE relay_queue SET attempts=attempts+1, next_try=? WHERE id IN `, []any{next.Unix()}, ids)
}

func (s *Store) relayExec(ctx context.Context, q string, args []any, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	for _, id := range ids {
		args = append(args, id)
	}
	q += "(" + strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",") + ")"
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(q, args...)
		return err
	})
}

// RelayPending counts queued listens for userID.
func (s *Store) RelayPending(ctx context.Context, userID int64) int64 {
	var n int64
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM relay_queue WHERE user_id=?`, userID).Scan(&n)
	return n
}

// ClearRelay drops userID's relay queue.
func (s *Store) ClearRelay(ctx context.Context, userID int64) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM relay_queue WHERE user_id=?`, userID)
		return err
	})
}

// ResetRelayBackoff makes everything that failed for userID due immediately.
// Listens that wait for a deletion on the target keep waiting.
func (s *Store) ResetRelayBackoff(ctx context.Context, userID int64) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE relay_queue SET next_try=0 WHERE user_id=? AND attempts>0`, userID)
		return err
	})
}

// RelayEdit repeats a change of a local listen on the relay target. The target
// has its own ids, so the listen is found there by its time and names.
type RelayEdit struct {
	At     int64  `json:"at"`
	Artist string `json:"artist"`
	Track  string `json:"track"`
	// What it became. All unset: the listen was deleted.
	NewAt int64           `json:"new_at,omitempty"`
	Names *RelayEditNames `json:"names,omitempty"`
	// Progress: the copy on the target, once found, and the listen to submit
	// after it is gone.
	MSID   string          `json:"msid,omitempty"`
	Listen json.RawMessage `json:"listen,omitempty"`
}

type RelayEditNames struct {
	Artist string `json:"artist"`
	Track  string `json:"track"`
	Album  string `json:"album,omitempty"`
}

// queueRelayEdit records a changed (or deleted, if now is nil) listen for
// users who want their relay target to follow.
func queueRelayEdit(tx *sql.Tx, userID int64, old listenRow, now *listenRow) error {
	e := RelayEdit{At: old.at, Artist: old.credit, Track: old.title}
	if now != nil {
		e.NewAt = now.at
		if now.credit != old.credit || now.title != old.title || now.record != old.record {
			e.Names = &RelayEditNames{now.credit, now.title, now.record}
		}
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO relay_queue(user_id,payload,created_at,kind)
		SELECT id,?,?,'edit' FROM users WHERE id=? AND relay_edits=1 AND relay_enabled=1 AND relay_token!=''`, string(b), time.Now().Unix(), userID)
	return err
}

// RelayEdits returns all queued edits for userID in order, due or not.
func (s *Store) RelayEdits(ctx context.Context, userID int64) ([]RelayItem, error) {
	return s.relayItems(ctx, `SELECT id,user_id,payload,attempts,next_try FROM relay_queue WHERE user_id=? AND kind='edit' ORDER BY id`, userID)
}

// SaveRelayEdit stores the progress of an edit.
func (s *Store) SaveRelayEdit(ctx context.Context, id int64, e RelayEdit) error {
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE relay_queue SET payload=? WHERE id=?`, string(b), id)
		return err
	})
}

// RelayResubmit turns an edit whose old copy is gone into a listen to submit,
// not before the given unix time.
func (s *Store) RelayResubmit(ctx context.Context, id int64, listen []byte, after int64) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE relay_queue SET kind='', payload=?, attempts=0, next_try=? WHERE id=?`, string(listen), after, id)
		return err
	})
}

// RelayListensPending reports whether userID has listens still to be submitted.
func (s *Store) RelayListensPending(ctx context.Context, userID int64) bool {
	var one int
	s.db.QueryRowContext(ctx, `SELECT 1 FROM relay_queue WHERE user_id=? AND kind='' LIMIT 1`, userID).Scan(&one)
	return one == 1
}

func (s *Store) relayItems(ctx context.Context, q string, args ...any) ([]RelayItem, error) {
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RelayItem
	for rows.Next() {
		var it RelayItem
		if err := rows.Scan(&it.ID, &it.UserID, &it.Payload, &it.Attempts, &it.NextTry); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
}
