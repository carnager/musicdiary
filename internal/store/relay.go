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
	Payload  string
	Attempts int
}

// EnqueueRelay stores listens (ListenBrainz JSON) for the relay worker.
func (s *Store) EnqueueRelay(ctx context.Context, payloads [][]byte) error {
	if len(payloads) == 0 {
		return nil
	}
	now := time.Now().Unix()
	return s.Write(ctx, func(tx *sql.Tx) error {
		for _, p := range payloads {
			if _, err := tx.Exec(`INSERT INTO relay_queue(payload,created_at) VALUES(?,?)`, string(p), now); err != nil {
				return err
			}
		}
		return nil
	})
}

// DueRelay returns up to limit queued listens that may be tried now.
func (s *Store) DueRelay(ctx context.Context, limit int) ([]RelayItem, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, payload, attempts FROM relay_queue WHERE next_try<=? ORDER BY id LIMIT ?`, time.Now().Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RelayItem
	for rows.Next() {
		var it RelayItem
		if err := rows.Scan(&it.ID, &it.Payload, &it.Attempts); err != nil {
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

// RelayPending counts queued listens.
func (s *Store) RelayPending(ctx context.Context) int64 {
	var n int64
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM relay_queue`).Scan(&n)
	return n
}

// ClearRelay drops the whole queue.
func (s *Store) ClearRelay(ctx context.Context) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`DELETE FROM relay_queue`)
		return err
	})
}

// ResetRelayBackoff makes every queued listen due immediately.
func (s *Store) ResetRelayBackoff(ctx context.Context) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE relay_queue SET next_try=0`)
		return err
	})
}
