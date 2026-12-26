package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/importer"
	"musicdiary/internal/store"
)

func TestBackupAPI(t *testing.T) {
	s, st := newModuleServer(t, "music")
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, path, body, "", status)
	}
	if got := call("GET", "/api/backups", "", 200); !strings.Contains(got, `"backups":[]`) || !strings.Contains(got, `"days":0`) || !strings.Contains(got, `"keep":7`) {
		t.Fatal(got)
	}
	for _, body := range []string{`{"backup_days":"x"}`, `{"backup_days":"-1"}`, `{"backup_keep":"0"}`, `{"backup_keep":"1001"}`} {
		call("PUT", "/api/settings", body, 400)
	}
	call("PUT", "/api/settings", `{"backup_days":"7","backup_keep":"3"}`, 200)
	var made struct{ Name string }
	if err := json.Unmarshal([]byte(call("POST", "/api/backups", "", 201)), &made); err != nil {
		t.Fatal(err)
	}
	if got := call("GET", "/api/backups", "", 200); !strings.Contains(got, made.Name) || !strings.Contains(got, `"days":7`) {
		t.Fatal(got)
	}
	r := httptest.NewRequest("GET", "/api/backups/"+made.Name, nil)
	r.Header.Set("Accept-Encoding", "gzip")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "" || !bytes.HasPrefix(w.Body.Bytes(), []byte{0x1f, 0x8b}) {
		t.Fatal(w.Code, w.Header())
	}
	call("GET", "/api/backups/md.db", "", 404)
	call("GET", "/api/backups/..%2Fmd.db", "", 404)

	// Backups hold everyone's data: a scrobbler token or another user gets nothing.
	st.SetUserPassword(1, HashPassword("secret1"))
	token, _ := st.CreateToken(1, "player")
	diaryRequest(t, s, "GET", "/api/backups", "", token, 403)
	diaryRequest(t, s, "GET", "/api/backups/"+made.Name, "", token, 403)
	call("GET", "/api/backups/"+made.Name, "", 401)
	call("POST", "/api/backups", "", 401)
}

func TestMusicZipRoundTrip(t *testing.T) {
	ctx := context.Background()
	s, st := newModuleServer(t, "music")
	if _, err := st.AddListens(ctx, 1, []store.ListenInput{
		{Artist: "Artist", Track: "One", Album: "LP", ListenedAt: 1700000000},
		{Artist: "Artist", Track: "Two", ListenedAt: 1700000300},
	}); err != nil {
		t.Fatal(err)
	}
	st.SetLoved(ctx, 1, 1, true, 1700000001)
	st.LoveByName(ctx, 1, store.ListenInput{Artist: "Artist", Track: "Never played"}, 1700000002)
	data := diaryRequest(t, s, "GET", "/api/export?format=zip", "", "", 200)
	if _, err := zip.NewReader(strings.NewReader(data), int64(len(data))); err != nil {
		t.Fatal(err)
	}
	other, err := store.Open(filepath.Join(t.TempDir(), "other.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	file := filepath.Join(t.TempDir(), "music.zip")
	os.WriteFile(file, []byte(data), 0o600)
	done := make(chan struct{})
	if _, err := importer.NewManager(other, func() { close(done) }).StartFile(1, file, "music.zip"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("import did not finish")
	}
	loved, n, err := other.Loved(ctx, 1, 10, 0)
	if err != nil || n != 2 || loved[0].Title != "Never played" || *loved[1].LovedAt != 1700000001 {
		t.Fatal(loved, n, err)
	}
	if n, _ := other.ListenCount(ctx, 1); n != 2 {
		t.Fatal(n)
	}
}
