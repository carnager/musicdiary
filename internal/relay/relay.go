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

// Settings keys (used in API JSON payloads).
const (
	KeyEnabled = "relay_enabled"
	KeyURL     = "relay_url"
	KeyToken   = "relay_token"
	KeyEdits   = "relay_edits"
)

type userStatus struct {
	lastErr  string
	lastSent int64
}

type Relay struct {
	st     *store.Store
	client *http.Client
	wake   chan struct{}

	started time.Time

	mu      sync.Mutex
	status  map[int64]*userStatus
	deleted map[string]time.Time // copies deleted on the target, by user, time and names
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
	return &Relay{st: st, client: hc, wake: make(chan struct{}, 1), started: time.Now(), status: map[int64]*userStatus{}, deleted: map[string]time.Time{}}
}

func (r *Relay) userConfig(userID int64) (enabled bool, base, token string) {
	u, err := r.st.UserByID(userID)
	if err != nil {
		return false, "", ""
	}
	base = strings.TrimRight(strings.TrimSpace(u.RelayURL), "/")
	if base == "" {
		base = DefaultURL
	}
	base = strings.TrimSuffix(base, "/1")
	return u.RelayEnabled && u.RelayToken != "", base, u.RelayToken
}

// Enabled reports whether relaying is switched on and has a token for userID.
func (r *Relay) Enabled(userID int64) bool {
	ok, _, _ := r.userConfig(userID)
	return ok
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

// Enqueue queues listens for forwarding for userID, if relaying is enabled.
func (r *Relay) Enqueue(ctx context.Context, userID int64, ls []Listen) {
	if !r.Enabled(userID) || len(ls) == 0 {
		return
	}
	ps := make([][]byte, 0, len(ls))
	for _, l := range ls {
		b, err := json.Marshal(l)
		if err == nil {
			ps = append(ps, b)
		}
	}
	if err := r.st.EnqueueRelay(ctx, userID, ps); err != nil {
		log.Printf("relay: queue: %v", err)
		return
	}
	r.Wake()
}

// NowPlaying forwards a playing-now update for userID in the background.
func (r *Relay) NowPlaying(userID int64, trackMetadata json.RawMessage) {
	ok, base, token := r.userConfig(userID)
	if !ok {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := r.submit(ctx, base, token, "playing_now", []json.RawMessage{mustJSON(Listen{TrackMetadata: trackMetadata})}); err != nil {
			log.Printf("relay: playing now (user %d): %v", userID, err)
		}
	}()
}

// Run processes the queue for all users until ctx ends.
func (r *Relay) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		r.flushAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-r.wake:
		case <-t.C:
		}
	}
}

func (r *Relay) flushAll(ctx context.Context) {
	uids, err := r.st.DueRelayUsers(ctx)
	if err != nil {
		return
	}
	for _, uid := range uids {
		for ctx.Err() == nil && r.flushUser(ctx, uid) {
		}
		// Edits need the listens before them to have arrived; moved listens are
		// submitted again afterwards.
		if r.flushEdits(ctx, uid) {
			for ctx.Err() == nil && r.flushUser(ctx, uid) {
			}
		}
	}
}

// flushUser sends one batch for userID; reports whether another batch may be due.
func (r *Relay) flushUser(ctx context.Context, userID int64) bool {
	ok, base, token := r.userConfig(userID)
	if !ok {
		return false
	}
	items, err := r.st.DueRelay(ctx, userID, batchSize)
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
	code, err := r.submit(ctx, base, token, typ, payload)
	switch {
	case err == nil:
		r.st.RelayDone(ctx, ids)
		r.setStatus(userID, "", time.Now().Unix())
		return len(items) == batchSize
	case code == 400 && len(items) > 1:
		// One bad listen spoils the batch: send them one by one.
		for i, p := range payload {
			c, err := r.submit(ctx, base, token, "single", []json.RawMessage{p})
			if err == nil || c == 400 {
				if err != nil {
					log.Printf("relay: dropping listen rejected by server: %v: %s", err, p)
				}
				r.st.RelayDone(ctx, ids[i:i+1])
				continue
			}
			r.fail(ctx, userID, ids[i:], items[i].Attempts, err)
			return false
		}
		r.setStatus(userID, "", time.Now().Unix())
		return true
	case code == 400:
		log.Printf("relay: dropping listen rejected by server: %v: %s", err, payload[0])
		r.st.RelayDone(ctx, ids)
		r.setStatus(userID, err.Error(), 0)
		return true
	default:
		r.fail(ctx, userID, ids, items[0].Attempts, err)
		return false
	}
}

func (r *Relay) fail(ctx context.Context, userID int64, ids []int64, attempts int, err error) {
	// 1, 2, 4 … minutes, at most 1 hour
	d := time.Minute << min(attempts, 6)
	if d > time.Hour {
		d = time.Hour
	}
	log.Printf("relay (user %d): %v (retrying %d items in %s)", userID, err, len(ids), d)
	r.st.RelayRetry(ctx, ids, time.Now().Add(d))
	r.setStatus(userID, err.Error(), 0)
}

func (r *Relay) setStatus(userID int64, e string, sent int64) {
	r.mu.Lock()
	st := r.status[userID]
	if st == nil {
		st = &userStatus{}
		r.status[userID] = st
	}
	st.lastErr = e
	if sent > 0 {
		st.lastSent = sent
	}
	r.mu.Unlock()
}

// Status is shown in the user's settings.
func (r *Relay) Status(ctx context.Context, userID int64) map[string]any {
	r.mu.Lock()
	st := r.status[userID]
	var lastErr string
	var lastSent int64
	if st != nil {
		lastErr, lastSent = st.lastErr, st.lastSent
	}
	r.mu.Unlock()
	return map[string]any{"enabled": r.Enabled(userID), "pending": r.st.RelayPending(ctx, userID), "error": lastErr, "last_sent": lastSent}
}

// Retry makes all queued listens for userID due now.
func (r *Relay) Retry(ctx context.Context, userID int64) error {
	if err := r.st.ResetRelayBackoff(ctx, userID); err != nil {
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

func (r *Relay) submit(ctx context.Context, base, token, typ string, payload []json.RawMessage) (int, error) {
	return r.call(ctx, "POST", base, "/1/submit-listens", token, map[string]any{"listen_type": typ, "payload": payload}, nil)
}

// call sends one API request and decodes the answer into out, if given.
func (r *Relay) call(ctx context.Context, method, base, path, token string, in, out any) (int, error) {
	if pu, err := url.Parse(base); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return 0, errors.New("relay URL must be a valid http:// or https:// URL")
	}
	var body io.Reader
	if in != nil {
		body = bytes.NewReader(mustJSON(in))
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, body)
	if err != nil {
		return 0, err
	}
	req.Header.Set("Authorization", "Token "+token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := r.client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 200 {
		if out != nil {
			if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(out); err != nil {
				return 0, fmt.Errorf("unexpected answer to %s: %w", path, err)
			}
		}
		waitForQuota(ctx, resp.Header)
		return 200, nil
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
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
