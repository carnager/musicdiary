package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

// fakeHistory is a ListenBrainz that remembers its listens.
type fakeHistory struct {
	listens []map[string]any
	lookups int
	fail    string // path that answers 503
}

func (f *fakeHistory) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if f.fail != "" && strings.HasPrefix(r.URL.Path, f.fail) {
		w.WriteHeader(503)
		return
	}
	var req map[string]any
	if r.Method == "POST" {
		json.NewDecoder(r.Body).Decode(&req)
	}
	switch {
	case r.URL.Path == "/1/validate-token":
		w.Write([]byte(`{"valid":true,"user_name":"some one"}`))
	case r.URL.Path == "/1/submit-listens":
		for _, x := range req["payload"].([]any) {
			l := x.(map[string]any)
			tm := l["track_metadata"].(map[string]any)
			l["recording_msid"] = fmt.Sprint(tm["artist_name"], "/", tm["track_name"], "/", tm["release_name"])
			tm["mbid_mapping"] = map[string]any{"recording_mbid": "guess"}
			f.listens = append(f.listens, l)
		}
	case r.URL.Path == "/1/user/some one/listens":
		f.lookups++
		before, _ := strconv.ParseFloat(r.URL.Query().Get("max_ts"), 64)
		out := []map[string]any{}
		for _, l := range f.listens {
			if l["listened_at"].(float64) < before {
				out = append(out, l)
			}
		}
		slices.SortFunc(out, func(a, b map[string]any) int {
			return int(b["listened_at"].(float64) - a["listened_at"].(float64))
		})
		json.NewEncoder(w).Encode(map[string]any{"payload": map[string]any{"listens": out[:min(len(out), pageSize)]}})
	case r.URL.Path == "/1/delete-listen":
		f.listens = slices.DeleteFunc(f.listens, func(l map[string]any) bool {
			return l["listened_at"] == req["listened_at"] && l["recording_msid"] == req["recording_msid"]
		})
	default:
		w.WriteHeader(404)
	}
}

func (f *fakeHistory) String() string {
	var out []string
	for _, l := range f.listens {
		tm := l["track_metadata"].(map[string]any)
		out = append(out, fmt.Sprint(l["listened_at"].(float64)-1700000000, " ", l["recording_msid"], " ", tm["additional_info"].(map[string]any)["recording_mbid"]))
	}
	slices.Sort(out)
	return strings.Join(out, "; ")
}

func TestRelayEdits(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	fake := &fakeHistory{}
	srv := httptest.NewServer(fake)
	defer srv.Close()
	r := New(st)
	r.started = time.Now().Add(-time.Hour)

	const mbid = "11111111-1111-4111-8111-111111111111"
	add := func(relayed bool, ins ...store.ListenInput) {
		t.Helper()
		if _, err := st.AddListens(ctx, 1, ins); err != nil {
			t.Fatal(err)
		}
		for _, in := range ins {
			if relayed {
				r.Enqueue(ctx, 1, []Listen{FromInput(in)})
			}
		}
	}
	edit := func(edits ...store.ListenEdit) {
		t.Helper()
		if _, err := st.EditListens(ctx, 1, edits); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string, pending int64) {
		t.Helper()
		r.flushAll(ctx)
		if got := fake.String(); got != want || st.RelayPending(ctx, 1) != pending {
			t.Fatalf("got %s (%d queued), want %s (%d)", got, st.RelayPending(ctx, 1), want, pending)
		}
	}
	in := func(track string, at int64) store.ListenInput {
		return store.ListenInput{Artist: "Levellers", Track: track, Album: "LP", ListenedAt: 1700000000 + at, RecordingMBID: mbid}
	}

	on, tok := true, "secret"
	st.SetUserRelay(1, &on, &srv.URL, &tok)
	add(true, in("One", 0), in("Two", 1000), in("Three", 2000))
	add(false, in("Imported", 3000))
	three := "0 Levellers/One/LP " + mbid + "; 1000 Levellers/Two/LP " + mbid + "; 2000 Levellers/Three/LP " + mbid
	check(three, 0)

	// Nothing leaves the server before the option is on.
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000001})
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000000})
	check(three, 0)
	if fake.lookups != 0 {
		t.Fatal("looked up listens while off")
	}
	st.SetUserRelayEdits(1, true)

	// Move, rename and delete. A listen that was never relayed is not added.
	r.status[1].lastSent = 0
	name, album := "Won", "EP"
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000500}, store.ListenEdit{ID: 2, Track: &name}, store.ListenEdit{ID: 4, ListenedAt: 1700003500})
	st.DeleteListen(ctx, 1, 3)
	check("1000 Levellers/Won/LP <nil>; 500 Levellers/One/LP "+mbid, 0)
	if fake.lookups > 3 {
		t.Fatal("lookups are not shared:", fake.lookups)
	}

	// Two changes in a row, with an outage between deletion and submission.
	fake.fail = "/1/submit"
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000600})
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000700})
	check("1000 Levellers/Won/LP <nil>", 2)
	fake.fail = ""
	r.Retry(ctx, 1)
	check("1000 Levellers/Won/LP <nil>; 700 Levellers/One/LP "+mbid, 0)

	// ListenBrainz deletes with a delay, so going back has to wait for it.
	edit(store.ListenEdit{ID: 1, ListenedAt: 1700000600})
	check("1000 Levellers/Won/LP <nil>", 1)
	r.Retry(ctx, 1)
	check("1000 Levellers/Won/LP <nil>", 1)
	st.DB().Exec("UPDATE relay_queue SET next_try=0")
	check("1000 Levellers/Won/LP <nil>; 600 Levellers/One/LP "+mbid, 0)

	// Another album at the same time has its own id and needs no waiting.
	edit(store.ListenEdit{ID: 1, Album: &album})
	check("1000 Levellers/Won/LP <nil>; 600 Levellers/One/EP "+mbid, 0)

	// A listen sent a moment ago may not be visible yet.
	hidden := fake.listens
	fake.listens = nil
	r.status[1].lastSent = time.Now().Unix()
	st.DeleteListen(ctx, 1, 1)
	check("", 1)
	fake.listens = hidden
	r.Retry(ctx, 1)
	check("1000 Levellers/Won/LP <nil>", 0)

	// Switching the option off drops changes that have not begun.
	fake.fail = "/1/"
	st.DeleteListen(ctx, 1, 2)
	check("1000 Levellers/Won/LP <nil>", 1)
	st.SetUserRelayEdits(1, false)
	check("1000 Levellers/Won/LP <nil>", 0)
}
