package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	enr := enrich.New(st, filepath.Join(dir, "images"))
	imp := importer.NewManager(st, func() {})
	rel := relay.New(st)
	static := fstest.MapFS{"index.html": {Data: []byte("<html></html>")}}
	srv := New(st, enr, imp, rel, static, "test", filepath.Join(dir, "tmp"))
	return srv, st
}

func getJSON(t *testing.T, srv *Server, path string, wantCode int) map[string]any {
	t.Helper()
	req := httptest.NewRequest("GET", path, nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != wantCode {
		t.Fatalf("GET %s -> %d (want %d): %s", path, rec.Code, wantCode, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("GET %s invalid JSON: %v", path, err)
	}
	return out
}

func TestListensAPIAndArtistTracks(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	ins := []store.ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: time.Date(2025, 2, 15, 10, 0, 0, 0, time.UTC).Unix()},
		{Artist: "Radiohead", Track: "Weird Fishes", Album: "In Rainbows", ListenedAt: time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC).Unix()},
		{Artist: "Radiohead", Track: "Nude", Album: "In Rainbows", ListenedAt: time.Date(2025, 3, 15, 10, 0, 0, 0, time.UTC).Unix()},
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: time.Date(2025, 3, 20, 10, 0, 0, 0, time.UTC).Unix()},
		{Artist: "Portishead", Track: "Glory Box", Album: "Dummy", ListenedAt: time.Date(2025, 3, 10, 10, 0, 0, 0, time.UTC).Unix()},
	}
	if _, err := st.AddListens(ctx, ins); err != nil {
		t.Fatal(err)
	}
	res, err := st.Search(ctx, "Radiohead", 5)
	if err != nil || len(res.Artists) == 0 {
		t.Fatalf("Search: %v", err)
	}
	aid := res.Artists[0].ID

	// Filtered by artist + date range + ascending order + pagination.
	p1 := getJSON(t, srv, fmt.Sprintf("/api/listens?artist_id=%d&from=2025-03-01&to=2025-03-31&order=asc&limit=2", aid), 200)
	if int(p1["total"].(float64)) != 3 {
		t.Fatalf("total = %v, want 3", p1["total"])
	}
	if p1["has_more"] != true {
		t.Fatalf("has_more = %v, want true", p1["has_more"])
	}
	artistObj, ok := p1["artist"].(map[string]any)
	if !ok || artistObj["name"] != "Radiohead" {
		t.Fatalf("unexpected artist summary: %v", p1["artist"])
	}
	ls1 := p1["listens"].([]any)
	if len(ls1) != 2 {
		t.Fatalf("page1 len = %d, want 2", len(ls1))
	}
	last := ls1[1].(map[string]any)
	p2 := getJSON(t, srv, fmt.Sprintf("/api/listens?artist_id=%d&from=2025-03-01&to=2025-03-31&order=asc&limit=2&after=%.0f&after_id=%.0f",
		aid, last["listened_at"].(float64), last["id"].(float64)), 200)
	if p2["has_more"] != false {
		t.Fatalf("page2 has_more = %v, want false", p2["has_more"])
	}
	ls2 := p2["listens"].([]any)
	if len(ls2) != 1 || ls2[0].(map[string]any)["track"] != "Reckoner" {
		t.Fatalf("page2 listens = %v, want [Reckoner]", ls2)
	}

	// Validation & 404 checks.
	getJSON(t, srv, "/api/listens?artist_id=999999", 404)
	getJSON(t, srv, "/api/listens?from=not-a-date", 400)
	getJSON(t, srv, "/api/listens?order=sideways", 400)

	// Artist detail includes tracks_total; /tracks endpoint paginates.
	art := getJSON(t, srv, fmt.Sprintf("/api/artists/%d", aid), 200)
	if int(art["tracks_total"].(float64)) != 3 {
		t.Fatalf("tracks_total = %v, want 3", art["tracks_total"])
	}
	trPage := getJSON(t, srv, fmt.Sprintf("/api/artists/%d/tracks?limit=2&offset=1", aid), 200)
	if int(trPage["total"].(float64)) != 3 || len(trPage["tracks"].([]any)) != 2 {
		t.Fatalf("artist tracks page = %v", trPage)
	}
}
