// Package relay forwards incoming scrobbles to a ListenBrainz compatible
// server (listenbrainz.org by default).
//
// Listens are stored in a queue in the database first, so they survive
// restarts and outages of the target; now-playing updates are sent once and
// never retried.
package relay

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/store"
)

const (
	DefaultURL = "https://api.listenbrainz.org"
	userAgent  = "musicdiary/1.0 ( self-hosted scrobble diary )"
	batchSize  = 100
)

// Settings keys.
const (
	KeyEnabled = "relay_enabled"
	KeyURL     = "relay_url"
	KeyToken   = "relay_token"
)

type Relay struct {
	st     *store.Store
	client *http.Client
	wake   chan struct{}

	mu       sync.Mutex
	lastErr  string
	lastSent int64
}

func New(st *store.Store) *Relay {
	hc := &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
				return errors.New("disallowed redirect scheme")
			}
			return nil
		},
	}
	return &Relay{st: st, client: hc, wake: make(chan struct{}, 1)}
}

// Enabled reports whether relaying is switched on and has a token.
func (r *Relay) Enabled() bool {
	return r.st.Setting(KeyEnabled) == "1" && r.st.Setting(KeyToken) != ""
}

func (r *Relay) base() string {
	u := strings.TrimRight(strings.TrimSpace(r.st.Setting(KeyURL)), "/")
	if u == "" {
		u = DefaultURL
	}
	return strings.TrimSuffix(u, "/1")
}

// Wake makes the worker look at the queue now.
func (r *Relay) Wake() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// Listen is a ListenBrainz listen reduced to what submit-listens accepts.
type Listen struct {
	ListenedAt    int64           `json:"listened_at,omitempty"`
	TrackMetadata json.RawMessage `json:"track_metadata"`
}

// Enqueue queues listens for forwarding, if the relay is enabled.
func (r *Relay) Enqueue(ctx context.Context, ls []Listen) {
	if !r.Enabled() || len(ls) == 0 {
		return
	}
	ps := make([][]byte, 0, len(ls))
	for _, l := range ls {
		b, err := json.Marshal(l)
		if err == nil {
			ps = append(ps, b)
		}
	}
	if err := r.st.EnqueueRelay(ctx, ps); err != nil {
		log.Printf("relay: queue: %v", err)
		return
	}
	r.Wake()
}

// NowPlaying forwards a playing-now update in the background.
func (r *Relay) NowPlaying(trackMetadata json.RawMessage) {
	if !r.Enabled() {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := r.submit(ctx, "playing_now", []json.RawMessage{mustJSON(Listen{TrackMetadata: trackMetadata})}); err != nil {
			log.Printf("relay: playing now: %v", err)
		}
	}()
}

// Run processes the queue until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		for r.Enabled() && r.flush(ctx) {
		}
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-t.C:
		}
	}
}

// flush sends one batch; it reports whether another batch may be due.
func (r *Relay) flush(ctx context.Context) bool {
	items, err := r.st.DueRelay(ctx, batchSize)
	if err != nil || len(items) == 0 {
		return false
	}
	ids := make([]int64, len(items))
	payload := make([]json.RawMessage, len(items))
	for i, it := range items {
		ids[i] = it.ID
		payload[i] = json.RawMessage(it.Payload)
	}
	typ := "import"
	if len(items) == 1 {
		typ = "single"
	}
	code, err := r.submit(ctx, typ, payload)
	switch {
	case err == nil:
		r.st.RelayDone(ctx, ids)
		r.setStatus("", time.Now().Unix())
		return len(items) == batchSize
	case code == 400 && len(items) > 1:
		// One bad listen spoils the batch: send them one by one.
		for i, p := range payload {
			c, err := r.submit(ctx, "single", []json.RawMessage{p})
			if err == nil || c == 400 {
				if err != nil {
					log.Printf("relay: dropping listen rejected by server: %v: %s", err, p)
				}
				r.st.RelayDone(ctx, ids[i:i+1])
				continue
			}
			r.fail(ctx, ids[i:], items[i].Attempts, err)
			return false
		}
		r.setStatus("", time.Now().Unix())
		return true
	case code == 400:
		log.Printf("relay: dropping listen rejected by server: %v: %s", err, payload[0])
		r.st.RelayDone(ctx, ids)
		r.setStatus(err.Error(), 0)
		return true
	default:
		r.fail(ctx, ids, items[0].Attempts, err)
		return false
	}
}

func (r *Relay) fail(ctx context.Context, ids []int64, attempts int, err error) {
	// 1, 2, 4 … minutes, at most 1 hour
	d := time.Minute << min(attempts, 6)
	if d > time.Hour {
		d = time.Hour
	}
	log.Printf("relay: %v (retrying %d listens in %s)", err, len(ids), d)
	r.st.RelayRetry(ctx, ids, time.Now().Add(d))
	r.setStatus(err.Error(), 0)
}

func (r *Relay) setStatus(e string, sent int64) {
	r.mu.Lock()
	r.lastErr = e
	if sent > 0 {
		r.lastSent = sent
	}
	r.mu.Unlock()
}

// Status is shown in the settings.
func (r *Relay) Status(ctx context.Context) map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return map[string]any{"enabled": r.Enabled(), "pending": r.st.RelayPending(ctx), "error": r.lastErr, "last_sent": r.lastSent}
}

// Retry makes all queued listens due now.
func (r *Relay) Retry(ctx context.Context) error {
	if err := r.st.ResetRelayBackoff(ctx); err != nil {
		return err
	}
	r.Wake()
	return nil
}

// Validate checks the configured token against the target server.
func (r *Relay) Validate(ctx context.Context, base, token string) (string, error) {
	if base == "" {
		base = DefaultURL
	}
	base = strings.TrimSuffix(strings.TrimRight(strings.TrimSpace(base), "/"), "/1")
	if pu, err := url.Parse(base); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return "", errors.New("relay URL must be a valid http:// or https:// URL")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", base+"/1/validate-token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("User-Agent", userAgent)
	resp, err := r.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var v struct {
		Valid    bool   `json:"valid"`
		UserName string `json:"user_name"`
		Message  string `json:"message"`
		Error    string `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&v); err != nil {
		return "", fmt.Errorf("%s: unexpected response (HTTP %d)", base, resp.StatusCode)
	}
	if !v.Valid {
		msg := v.Message
		if msg == "" {
			msg = v.Error
		}
		if msg == "" {
			msg = "token invalid"
		}
		return "", errors.New(msg)
	}
	return v.UserName, nil
}

func (r *Relay) submit(ctx context.Context, typ string, payload []json.RawMessage) (int, error) {
	base := r.base()
	if pu, err := url.Parse(base); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return 0, errors.New("relay URL must be a valid http:// or https:// URL")
	}
	body := mustJSON(map[string]any{"listen_type": typ, "payload": payload})
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/1/submit-listens", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Token "+r.st.Setting(KeyToken))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode == 200 {
		return 200, nil
	}
	var e struct {
		Error string `json:"error"`
	}
	msg := strings.TrimSpace(string(b))
	if json.Unmarshal(b, &e) == nil && e.Error != "" {
		msg = e.Error
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return resp.StatusCode, fmt.Errorf("HTTP %d: %s", resp.StatusCode, msg)
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

// FromInput builds a listen from a native API submission.
func FromInput(in store.ListenInput) Listen {
	ai := map[string]any{"submission_client": "musicdiary"}
	if in.Client != "" {
		ai["media_player"] = in.Client
	}
	if in.RecordingMBID != "" {
		ai["recording_mbid"] = in.RecordingMBID
	}
	if in.ReleaseMBID != "" {
		ai["release_mbid"] = in.ReleaseMBID
	}
	if in.ReleaseGroupMBID != "" {
		ai["release_group_mbid"] = in.ReleaseGroupMBID
	}
	if in.ArtistMBID != "" {
		ai["artist_mbids"] = []string{in.ArtistMBID}
	}
	if in.DurationMs > 0 {
		ai["duration_ms"] = in.DurationMs
	}
	tm := map[string]any{"artist_name": in.Artist, "track_name": in.Track, "additional_info": ai}
	if in.Album != "" {
		tm["release_name"] = in.Album
	}
	return Listen{ListenedAt: in.ListenedAt, TrackMetadata: mustJSON(tm)}
}
