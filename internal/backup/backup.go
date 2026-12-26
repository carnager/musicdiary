// Package backup writes copies of the database while the server is running and
// keeps the latest few of them.
package backup

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/store"
)

// Server settings. Without an interval, backups are only made on request.
const (
	KeyDays = "backup_days" // days between backups
	KeyKeep = "backup_keep" // number of backups to keep

	DefaultKeep = 7
	MaxDays     = 365
	MaxKeep     = 1000
)

const (
	layout     = "20060102-150405" // UTC
	workPrefix = ".musicdiary-backup-"
)

// Only files with this name are listed and cleaned up.
var nameRe = regexp.MustCompile(`^musicdiary-(\d{8}-\d{6})\.db\.gz$`)

var ErrBusy = errors.New("a backup is already running")

type File struct {
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Created int64  `json:"created_at"`
}

type Manager struct {
	st  *store.Store
	dir string
	now func() time.Time

	busy sync.Mutex // held while a backup is written

	mu      sync.Mutex
	lastErr string
	failed  time.Time
}

func New(st *store.Store, dir string) *Manager {
	return &Manager{st: st, dir: dir, now: time.Now}
}

func (m *Manager) Dir() string { return m.dir }

func (m *Manager) Days() int { return m.setting(KeyDays, 0, MaxDays) }
func (m *Manager) Keep() int { return m.setting(KeyKeep, DefaultKeep, MaxKeep) }

func (m *Manager) setting(key string, def, most int) int {
	n, err := strconv.Atoi(m.st.Setting(key))
	if err != nil || n < 1 || n > most {
		return def
	}
	return n
}

// Error is the reason why the last backup failed, if it did.
func (m *Manager) Error() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastErr
}

// List returns the backups in the directory, latest first.
func (m *Manager) List() ([]File, error) {
	entries, err := os.ReadDir(m.dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	out := []File{}
	for _, e := range entries {
		match := nameRe.FindStringSubmatch(e.Name())
		if match == nil || !e.Type().IsRegular() {
			continue
		}
		at, err := time.Parse(layout, match[1])
		if err != nil {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, File{Name: e.Name(), Size: info.Size(), Created: at.Unix()})
	}
	slices.SortFunc(out, func(a, b File) int { return int(b.Created - a.Created) })
	return out, nil
}

// Path returns the location of a listed backup.
func (m *Manager) Path(name string) (string, bool) {
	if !nameRe.MatchString(name) {
		return "", false
	}
	return filepath.Join(m.dir, name), true
}

// Create writes a backup and then deletes the oldest ones beyond the limit.
func (m *Manager) Create(ctx context.Context) (File, error) {
	if !m.busy.TryLock() {
		return File{}, ErrBusy
	}
	defer m.busy.Unlock()
	f, err := m.write(ctx)
	if err == nil {
		err = m.prune()
	}
	m.mu.Lock()
	m.lastErr, m.failed = "", time.Time{}
	if err != nil {
		m.lastErr, m.failed = err.Error(), m.now()
	}
	m.mu.Unlock()
	return f, err
}

func (m *Manager) write(ctx context.Context) (File, error) {
	if err := os.MkdirAll(m.dir, 0o700); err != nil {
		return File{}, err
	}
	at := m.now().UTC()
	name := "musicdiary-" + at.Format(layout) + ".db.gz"
	target := filepath.Join(m.dir, name)
	if _, err := os.Stat(target); err == nil {
		return File{}, fmt.Errorf("%s already exists", name)
	}
	m.clean()
	work, err := os.MkdirTemp(m.dir, workPrefix+"*")
	if err != nil {
		return File{}, err
	}
	defer os.RemoveAll(work)

	// A consistent copy that does not hold up scrobbles.
	raw := filepath.Join(work, "copy.db")
	if _, err := m.st.DB().ExecContext(ctx, `VACUUM INTO ?`, raw); err != nil {
		return File{}, fmt.Errorf("copy database: %w", err)
	}
	packed := raw + ".gz"
	size, err := compress(ctx, packed, raw)
	if err != nil {
		return File{}, err
	}
	// Under its final name only when complete.
	if err := os.Rename(packed, target); err != nil {
		return File{}, err
	}
	return File{Name: name, Size: size, Created: at.Unix()}, nil
}

// clean removes working directories of backups that were interrupted.
func (m *Manager) clean() {
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && e.IsDir() && strings.HasPrefix(e.Name(), workPrefix) && time.Since(info.ModTime()) > 24*time.Hour {
			os.RemoveAll(filepath.Join(m.dir, e.Name()))
		}
	}
}

func compress(ctx context.Context, to, from string) (int64, error) {
	in, err := os.Open(from)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	// The database holds password hashes and access tokens.
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return 0, err
	}
	defer out.Close()
	gz := gzip.NewWriter(out)
	if _, err := io.Copy(gz, contextReader{ctx, in}); err != nil {
		return 0, err
	}
	if err := gz.Close(); err != nil {
		return 0, err
	}
	if err := out.Sync(); err != nil {
		return 0, err
	}
	info, err := out.Stat()
	if err != nil {
		return 0, err
	}
	return info.Size(), out.Close()
}

type contextReader struct {
	ctx context.Context
	r   io.Reader
}

func (c contextReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

func (m *Manager) prune() error {
	files, err := m.List()
	if err != nil {
		return err
	}
	for _, f := range files[min(m.Keep(), len(files)):] {
		if err := os.Remove(filepath.Join(m.dir, f.Name)); err != nil {
			return fmt.Errorf("remove old backup: %w", err)
		}
	}
	return nil
}

func (m *Manager) due() bool {
	days := m.Days()
	if days == 0 {
		return false
	}
	m.mu.Lock()
	failed := m.failed
	m.mu.Unlock()
	if m.now().Sub(failed) < time.Hour {
		return false
	}
	files, err := m.List()
	if err != nil || len(files) == 0 {
		return true
	}
	// A minute of slack, so daily backups stay at the same time of day.
	next := time.Unix(files[0].Created, 0).AddDate(0, 0, days).Add(-time.Minute)
	return !m.now().Before(next)
}

// Run makes the scheduled backups until ctx ends.
func (m *Manager) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		if m.due() {
			f, err := m.Create(ctx)
			switch {
			case ctx.Err() != nil:
				return
			case errors.Is(err, ErrBusy):
			case err != nil:
				log.Printf("backup: %v", err)
			default:
				log.Printf("backup: wrote %s", f.Name)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
