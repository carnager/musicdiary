package store

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// RelayItem is a listen waiting to be forwarded to another server.
type RelayItem struct {
	ID       int64
	UserID   int64
	Payload  string
	Attempts int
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
	rows, err := s.db.QueryContext(ctx, `SELECT id, user_id, payload, attempts FROM relay_queue WHERE user_id=? AND next_try<=? ORDER BY id LIMIT ?`, userID, time.Now().Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RelayItem
	for rows.Next() {
		var it RelayItem
		if err := rows.Scan(&it.ID, &it.UserID, &it.Payload, &it.Attempts); err != nil {
			return nil, err
		}
		out = append(out, it)
	}
	return out, rows.Err()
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

// ResetRelayBackoff makes every queued listen for userID due immediately.
func (s *Store) ResetRelayBackoff(ctx context.Context, userID int64) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE relay_queue SET next_try=0 WHERE user_id=?`, userID)
		return err
	})
}
