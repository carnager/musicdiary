package backup

import (
	"compress/gzip"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestBackups(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddListens(ctx, 1, []store.ListenInput{{Artist: "Artist", Track: "One", ListenedAt: 1700000000}}); err != nil {
		t.Fatal(err)
	}
	m := New(st, filepath.Join(root, "backups"))
	now := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	m.now = func() time.Time { return now }
	if m.due() {
		t.Fatal("due without a schedule")
	}
	st.SetSetting(KeyDays, "1")
	st.SetSetting(KeyKeep, "2")
	if !m.due() {
		t.Fatal("the first backup is not due")
	}
	first, err := m.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(ctx); err == nil || m.Error() == "" {
		t.Fatal("overwrote a backup")
	}
	if now = now.Add(23 * time.Hour); m.due() {
		t.Fatal("due too early")
	}
	// Other files are never touched.
	other := filepath.Join(m.dir, "musicdiary-20200101-000000.db.gz.mine")
	os.WriteFile(other, nil, 0o600)
	for range 2 {
		now = now.Add(25 * time.Hour)
		if !m.due() {
			t.Fatal("not due")
		}
		if _, err := m.Create(ctx); err != nil || m.Error() != "" {
			t.Fatal(err)
		}
	}
	files, err := m.List()
	if err != nil || len(files) != 2 || files[0].Created != now.Unix() || files[1].Name == first.Name {
		t.Fatal(files, err)
	}
	if left, _ := os.ReadDir(m.dir); len(left) != 3 {
		t.Fatal("unexpected files", left)
	}

	// A backup opens as a complete database.
	path, _ := m.Path(files[0].Name)
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	gz, err := gzip.NewReader(in)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(gz)
	if err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(root, "restored.db")
	os.WriteFile(restored, data, 0o600)
	copied, err := store.Open(restored, time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer copied.Close()
	if n, _ := copied.ListenCount(ctx, 1); n != 1 {
		t.Fatal(n)
	}

	for _, name := range []string{"../md.db", filepath.Base(other), strings.ToUpper(first.Name)} {
		if _, ok := m.Path(name); ok {
			t.Fatal("accepted", name)
		}
	}
}
