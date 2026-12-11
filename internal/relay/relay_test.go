package relay

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"musicdiary/internal/store"
)

type fakeLB struct {
	mu       sync.Mutex
	down     bool
	received []map[string]any
	types    []string
}

func (f *fakeLB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Token secret" {
		w.WriteHeader(401)
		w.Write([]byte(`{"code":401,"error":"Invalid authorization token."}`))
		return
	}
	if f.down {
		w.WriteHeader(503)
		return
	}
	var req struct {
		ListenType string           `json:"listen_type"`
		Payload    []map[string]any `json:"payload"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	for _, p := range req.Payload {
		if tm, _ := p["track_metadata"].(map[string]any); tm["track_name"] == "bad" {
			w.WriteHeader(400)
			w.Write([]byte(`{"code":400,"error":"bad listen"}`))
			return
		}
	}
	f.types = append(f.types, req.ListenType)
	f.received = append(f.received, req.Payload...)
	w.Write([]byte(`{"status":"ok"}`))
}

func listen(track string, at int64) Listen {
	return FromInput(store.ListenInput{Artist: "Levellers", Track: track, ListenedAt: at})
}

func TestRelay(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fake := &fakeLB{}
	srv := httptest.NewServer(fake)
	defer srv.Close()

	r := New(st)
	r.Enqueue(ctx, 1, []Listen{listen("One Way", 1)})
	if n := st.RelayPending(ctx, 1); n != 0 {
		t.Fatalf("queued %d listens while disabled", n)
	}

	en := true
	tok, u := "secret", srv.URL+"/1/"
	st.SetUserRelay(1, &en, &u, &tok)

	// target down: listens stay queued and are postponed
	fake.down = true
	r.Enqueue(ctx, 1, []Listen{listen("One Way", 1)})
	if r.flushUser(ctx, 1) || st.RelayPending(ctx, 1) != 1 {
		t.Fatal("listen not kept on failure")
	}
	if due, _ := st.DueRelay(ctx, 1, 10); len(due) != 0 {
		t.Fatal("failed listen not postponed")
	}

	// back up: a batch with one bad listen delivers the good ones
	fake.down = false
	r.Retry(ctx, 1)
	r.Enqueue(ctx, 1, []Listen{listen("bad", 2), listen("Beautiful Day", 3)})
	for r.flushUser(ctx, 1) {
	}
	if n := st.RelayPending(ctx, 1); n != 0 {
		t.Fatalf("%d listens left in queue", n)
	}
	if len(fake.received) != 2 {
		t.Fatalf("received %d listens, want 2", len(fake.received))
	}
	if fake.received[0]["listened_at"].(float64) != 1 || fake.received[1]["listened_at"].(float64) != 3 {
		t.Fatalf("unexpected listens %v", fake.received)
	}

	if u, err := r.Validate(ctx, srv.URL, "wrong"); err == nil {
		t.Fatalf("wrong token accepted (%q)", u)
	}
}
