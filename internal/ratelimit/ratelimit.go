// Package ratelimit provides process-wide request pacing per remote service.
package ratelimit

import (
	"context"
	"sync"
	"time"
)

// Limiter enforces a minimum spacing between requests.
type Limiter struct {
	mu   sync.Mutex
	gap  time.Duration
	last time.Time
}

func New(gap time.Duration) *Limiter { return &Limiter{gap: gap} }

// Wait blocks until the next request may be sent.
func (l *Limiter) Wait(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if d := time.Until(l.last.Add(l.gap)); d > 0 {
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	l.last = time.Now()
	return nil
}

// MusicBrainz allows one request per second per client; everything in the
// process (enrichment, imports) shares this limiter.
var MusicBrainz = New(1100 * time.Millisecond)
