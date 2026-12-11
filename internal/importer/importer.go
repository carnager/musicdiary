// Package importer imports listening history and loved tracks from
// Last.fm and ListenBrainz (via their APIs or export files).
package importer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"sync"
	"time"

	"musicdiary/internal/lb"
	"musicdiary/internal/store"
)

var apiKeyRe = regexp.MustCompile(`(?i)(api_key=)[^&\s"']+`)

func redactErr(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		cp := *ue
		cp.URL = apiKeyRe.ReplaceAllString(cp.URL, "${1}…")
		return &cp
	}
	msg := err.Error()
	if red := apiKeyRe.ReplaceAllString(msg, "${1}…"); red != msg {
		return errors.New(red)
	}
	return err
}

// Manager runs import jobs in the background.
type Manager struct {
	st     *store.Store
	onData func()
	http   *http.Client
	mu     sync.Mutex
	cancel map[int64]context.CancelFunc
}

func NewManager(st *store.Store, onData func()) *Manager {
	hc := &http.Client{
		Timeout: 60 * time.Second,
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
	return &Manager{st: st, onData: onData, http: hc, cancel: map[int64]context.CancelFunc{}}
}

// job tracks progress of one import and batches inserts.
type job struct {
	m                        *Manager
	id                       int64
	userID                   int64
	ctx                      context.Context
	buf                      []store.ListenInput
	imported, skipped, loved int64
	msg                      string
	lastUpdate               time.Time
	pendingLoves             []lb.Feedback
	unresolvedLoves          int64
}

func (j *job) add(in store.ListenInput) error {
	if in.Artist == "" || in.Track == "" || in.ListenedAt <= 0 {
		j.skipped++
		return nil
	}
	j.buf = append(j.buf, in)
	if len(j.buf) >= 1000 {
		return j.flush()
	}
	return nil
}

func (j *job) flush() error {
	if len(j.buf) == 0 {
		return nil
	}
	n, err := j.m.st.AddListens(j.ctx, j.userID, j.buf)
	if err != nil {
		return err
	}
	j.imported += int64(n)
	j.skipped += int64(len(j.buf) - n)
	j.buf = j.buf[:0]
	j.progress("")
	return nil
}

func (j *job) progress(msg string) {
	if msg != "" {
		j.msg = msg
	}
	if time.Since(j.lastUpdate) > time.Second {
		j.m.st.UpdateJob(j.id, j.imported, j.skipped, j.loved, j.msg)
		j.lastUpdate = time.Now()
	}
}

func (j *job) love(in store.ListenInput, at int64) {
	if in.Artist == "" || in.Track == "" {
		return
	}
	if at == 0 {
		at = time.Now().Unix()
	}
	if ok, err := j.m.st.LoveByName(j.ctx, j.userID, in, at); err == nil && ok {
		j.loved++
	}
}

func (m *Manager) start(userID int64, kind string, params any, run func(j *job) error) (int64, error) {
	p, _ := json.Marshal(params)
	id, err := m.st.CreateJob(userID, kind, string(p))
	if err != nil {
		return 0, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.mu.Lock()
	m.cancel[id] = cancel
	m.mu.Unlock()
	go func() {
		defer func() {
			m.mu.Lock()
			delete(m.cancel, id)
			m.mu.Unlock()
			cancel()
		}()
		j := &job{m: m, id: id, userID: userID, ctx: ctx}
		err := run(j)
		if err == nil {
			err = j.flush()
		}
		j.lastUpdate = time.Time{}
		j.progress("")
		switch {
		case ctx.Err() != nil:
			m.st.FinishJob(id, "cancelled", "cancelled")
		case err != nil:
			log.Printf("import %d (%s) failed: %v", id, kind, err)
			m.st.FinishJob(id, "failed", err.Error())
		default:
			msg := fmt.Sprintf("imported %d listens, %d duplicates skipped, %d loved tracks", j.imported, j.skipped, j.loved)
			if j.unresolvedLoves > 0 {
				msg += fmt.Sprintf(" (%d loves could not be matched to a track)", j.unresolvedLoves)
			}
			m.st.FinishJob(id, "done", msg)
		}
		if m.onData != nil {
			m.onData()
		}
	}()
	return id, nil
}

func (m *Manager) Cancel(userID, id int64) bool {
	owner, ok := m.st.JobOwner(id)
	if !ok || owner != userID {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.cancel[id]; ok {
		c()
		return true
	}
	return false
}

// getJSON fetches JSON with retries for rate limits and server errors.
func (m *Manager) getJSON(ctx context.Context, u string, header http.Header, v any) error {
	var lastErr error
	wait := time.Duration(0)
	for attempt := 0; attempt < 8; attempt++ {
		if attempt > 0 {
			if wait == 0 {
				wait = min(time.Duration(attempt)*1500*time.Millisecond, 10*time.Second)
			}
			select {
			case <-time.After(wait):
			case <-ctx.Done():
				return ctx.Err()
			}
			wait = 0
		}
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return redactErr(err)
		}
		req.Header.Set("User-Agent", "musicdiary/1.0")
		for k, vs := range header {
			req.Header[k] = vs
		}
		resp, err := m.http.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			lastErr = redactErr(err)
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		// ListenBrainz rate limiting
		if rem := resp.Header.Get("X-RateLimit-Remaining"); rem == "0" {
			if secs, _ := strconv.Atoi(resp.Header.Get("X-RateLimit-Reset-In")); secs > 0 {
				select {
				case <-time.After(time.Duration(secs) * time.Second):
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		if resp.StatusCode == 429 || resp.StatusCode >= 500 {
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
			if ra, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && ra > 0 && ra <= 60 {
				wait = time.Duration(ra) * time.Second
			}
			continue
		}
		if resp.StatusCode != 200 {
			var e struct {
				Error   any    `json:"error"`
				Message string `json:"message"`
			}
			json.Unmarshal(body, &e)
			if e.Message == "" {
				e.Message = fmt.Sprintf("HTTP %d", resp.StatusCode)
			}
			return fmt.Errorf("%s", e.Message)
		}
		return json.Unmarshal(body, v)
	}
	return lastErr
}

// StartFile imports an uploaded export file for userID. The file is removed afterwards.
func (m *Manager) StartFile(userID int64, path, name string) (int64, error) {
	return m.start(userID, "file", map[string]string{"file": name}, func(j *job) error {
		defer os.Remove(path)
		return importFile(j, path)
	})
}
