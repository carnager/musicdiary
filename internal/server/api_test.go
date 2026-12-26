package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"musicdiary/internal/backup"
	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
)

func newTestServer(t *testing.T) (*Server, *store.Store) {
	t.Helper()
	return newModuleServer(t, "music")
}

func newModuleServer(t *testing.T, modules string) (*Server, *store.Store) {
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
	srv, err := New(st, enr, imp, rel, backup.New(st, filepath.Join(dir, "backups")), static, "test", filepath.Join(dir, "tmp"), modules)
	if err != nil {
		t.Fatal(err)
	}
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
	if _, err := st.AddListens(ctx, 1, ins); err != nil {
		t.Fatal(err)
	}
	res, err := st.Search(ctx, 1, "Radiohead", 5)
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

	// Period-filtered artist endpoint (March 2025 only -> 3 plays, not 4).
	artMar := getJSON(t, srv, fmt.Sprintf("/api/artists/%d?period=month&date=2025-03-01", aid), 200)
	stMar := artMar["stats"].(map[string]any)
	if int(stMar["plays"].(float64)) != 3 {
		t.Fatalf("artist March plays = %v, want 3", stMar["plays"])
	}
}

func TestInsightsTagsMilestonesAndExportAPI(t *testing.T) {
	srv, st := newTestServer(t)
	ctx := context.Background()

	ins := []store.ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: time.Date(2025, 3, 1, 10, 0, 0, 0, time.UTC).Unix()},
		{Artist: "Radiohead", Track: "Nude", Album: "In Rainbows", ListenedAt: time.Date(2025, 3, 2, 10, 0, 0, 0, time.UTC).Unix()},
	}
	if _, err := st.AddListens(ctx, 1, ins); err != nil {
		t.Fatal(err)
	}
	sr, _ := st.Search(ctx, 1, "Radiohead", 1)
	aid := sr.Artists[0].ID
	st.SaveArtistEnrichment(aid, "", "", "", map[string]any{"genres": []string{"Art Rock"}, "area": "United Kingdom"})
	alSR, _ := st.Search(ctx, 1, "In Rainbows", 1)
	st.SaveAlbumEnrichment(alSR.Albums[0].ID, "", "", "", "", map[string]any{"tags": []string{"rollingstone.de"}})

	// Insights
	insRes := getJSON(t, srv, "/api/stats/insights", 200)
	genres := insRes["genres"].([]any)
	if len(genres) != 1 || genres[0].(map[string]any)["name"] != "art rock" {
		t.Fatalf("insights genres = %v", genres)
	}

	// Tag detail
	tagRes := getJSON(t, srv, "/api/tags/art%20rock", 200)
	if int(tagRes["plays"].(float64)) != 2 {
		t.Fatalf("tag plays = %v, want 2", tagRes["plays"])
	}

	// Album-only tag still returns a JSON array (not null) for artists.
	albumTagRes := getJSON(t, srv, "/api/tags/rollingstone.de", 200)
	artistsSlice, ok := albumTagRes["artists"].([]any)
	if !ok || len(artistsSlice) != 0 {
		t.Fatalf("album-only tag artists = %#v, want []", albumTagRes["artists"])
	}
	albumsSlice, ok := albumTagRes["albums"].([]any)
	if !ok || len(albumsSlice) != 1 {
		t.Fatalf("album-only tag albums = %#v, want 1 item", albumTagRes["albums"])
	}

	// Milestones
	msRes := getJSON(t, srv, "/api/stats/milestones", 200)
	if int(msRes["total"].(float64)) != 2 || len(msRes["items"].([]any)) != 1 {
		t.Fatalf("milestones = %v", msRes)
	}

	// Export JSONL
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/export?format=jsonl&artist_id=%d", aid), nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("export jsonl -> %d", rec.Code)
	}
	lines := strings.Split(strings.TrimSpace(rec.Body.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("export jsonl lines = %d, want 2", len(lines))
	}
	var line map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &line); err != nil || line["track_metadata"] == nil {
		t.Fatalf("bad jsonl line: %s", lines[0])
	}

	// Export CSV
	reqCSV := httptest.NewRequest("GET", "/api/export?format=csv", nil)
	recCSV := httptest.NewRecorder()
	srv.ServeHTTP(recCSV, reqCSV)
	if recCSV.Code != 200 {
		t.Fatalf("export csv -> %d", recCSV.Code)
	}
	rows, err := csv.NewReader(strings.NewReader(recCSV.Body.String())).ReadAll()
	if err != nil || len(rows) != 3 { // header + 2 listens
		t.Fatalf("export csv rows = %d err=%v", len(rows), err)
	}
}
