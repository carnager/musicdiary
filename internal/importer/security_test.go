package importer

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestImporterSecurityValidations(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	m := NewManager(st, nil)

	// Invalid BaseURL schemes must be rejected.
	for _, bad := range []string{"file:///etc/passwd", "ftp://example.com", "javascript:alert(1)", "://bad"} {
		if _, err := m.StartListenBrainz(1, ListenBrainzParams{User: "alice", BaseURL: bad, Listens: true}); err == nil {
			t.Fatalf("StartListenBrainz accepted invalid BaseURL %q", bad)
		}
	}

	// redactErr scrubs api_key from Last.fm errors.
	uerr := &url.Error{
		Op:  "Get",
		URL: "https://ws.audioscrobbler.com/2.0/?format=json&api_key=MYLFMSECRET&user=alice",
		Err: errors.New("timeout"),
	}
	if got := redactErr(uerr).Error(); strings.Contains(got, "MYLFMSECRET") {
		t.Fatalf("Last.fm api_key leaked in error: %q", got)
	}

	// budgetReader enforces cumulative uncompressed size cap.
	rem := int64(10)
	br := &budgetReader{r: bytes.NewReader(bytes.Repeat([]byte("a"), 32)), rem: &rem}
	buf := make([]byte, 16)
	if n, err := br.Read(buf); n != 10 || err != nil {
		t.Fatalf("first read = (%d, %v), want (10, nil)", n, err)
	}
	if _, err := br.Read(buf); err == nil {
		t.Fatal("expected budget exceeded error on second read")
	}

	// importZip rejects archives with too many entries.
	var zbuf bytes.Buffer
	zw := zip.NewWriter(&zbuf)
	for i := 0; i < maxZipFiles+1; i++ {
		if _, err := zw.Create("a"); err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	zr, err := zip.NewReader(bytes.NewReader(zbuf.Bytes()), int64(zbuf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	j := &job{m: m, ctx: context.Background()}
	if err := importZip(j, zr); err == nil || !strings.Contains(err.Error(), "too many files") {
		t.Fatalf("expected too many files error, got %v", err)
	}
}
