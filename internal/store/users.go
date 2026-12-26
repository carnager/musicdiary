package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

var (
	ErrUserExists = errors.New("username already taken")
	ErrLastAdmin  = errors.New("cannot remove the last admin")
)

// User represents a musicdiary account.
type User struct {
	ID           int64  `json:"id"`
	Username     string `json:"username"`
	PasswordHash string `json:"-"`
	IsAdmin      bool   `json:"is_admin"`
	Public       bool   `json:"public"`
	Timezone     string `json:"timezone"`
	RelayEnabled bool   `json:"-"`
	RelayURL     string `json:"-"`
	RelayToken   string `json:"-"`
	RelayEdits   bool   `json:"-"`
	LatestImport int64  `json:"-"`
	CreatedAt    int64  `json:"created_at"`
	Listens      int64  `json:"listens,omitempty"`
}

func (u *User) PasswordSet() bool { return u != nil && u.PasswordHash != "" }

const userCols = `id, username, password_hash, is_admin, public, timezone, relay_enabled, relay_url, relay_token, relay_edits, latest_import, created_at`

func scanUser(row interface{ Scan(...any) error }) (*User, error) {
	var u User
	var isAdmin, isPublic, relayEnabled, relayEdits int
	err := row.Scan(&u.ID, &u.Username, &u.PasswordHash, &isAdmin, &isPublic, &u.Timezone, &relayEnabled, &u.RelayURL, &u.RelayToken, &relayEdits, &u.LatestImport, &u.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.IsAdmin = isAdmin != 0
	u.Public = isPublic != 0
	u.RelayEnabled = relayEnabled != 0
	u.RelayEdits = relayEdits != 0
	return &u, nil
}

// ValidUsername reports whether a username is safe for URLs and ListenBrainz paths.
func ValidUsername(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	if strings.ContainsAny(name, "/\\ ?#%&@:") {
		return false
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return false
		}
	}
	return name != "." && name != ".."
}

func (s *Store) UserByID(id int64) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE id=?`, id))
}

func (s *Store) UserByUsername(username string) (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT `+userCols+` FROM users WHERE username=? COLLATE NOCASE`, strings.TrimSpace(username)))
}

// DefaultUser returns the first user (lowest id, typically the initial admin).
func (s *Store) DefaultUser() (*User, error) {
	return scanUser(s.db.QueryRow(`SELECT ` + userCols + ` FROM users ORDER BY id ASC LIMIT 1`))
}

func (s *Store) UserCount() int {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM users`).Scan(&n)
	return n
}

func (s *Store) AdminCount() int {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM users WHERE is_admin=1`).Scan(&n)
	return n
}

// AnyPublicUser reports whether at least one user has made their diary public.
func (s *Store) AnyPublicUser() bool {
	var n int
	s.db.QueryRow(`SELECT 1 FROM users WHERE public=1 LIMIT 1`).Scan(&n)
	return n == 1
}

// Users lists all accounts with their listen counts (for admin management).
func (s *Store) Users() ([]User, error) {
	rows, err := s.db.Query(`SELECT u.` + strings.ReplaceAll(userCols, ", ", ", u.") + `,
		(SELECT count(*) FROM listens l WHERE l.user_id = u.id)
		FROM users u ORDER BY u.id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []User{}
	for rows.Next() {
		var u User
		var isAdmin, isPublic, relayEnabled, relayEdits int
		if err := rows.Scan(&u.ID, &u.Username, &u.PasswordHash, &isAdmin, &isPublic, &u.Timezone, &relayEnabled, &u.RelayURL, &u.RelayToken, &relayEdits, &u.LatestImport, &u.CreatedAt, &u.Listens); err != nil {
			return nil, err
		}
		u.IsAdmin = isAdmin != 0
		u.Public = isPublic != 0
		u.RelayEnabled = relayEnabled != 0
		u.RelayEdits = relayEdits != 0
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) CreateUser(username, passwordHash string, isAdmin bool) (*User, error) {
	username = strings.TrimSpace(username)
	if !ValidUsername(username) {
		return nil, errors.New("invalid username")
	}
	adminInt := 0
	if isAdmin {
		adminInt = 1
	}
	now := time.Now().Unix()
	var id int64
	err := s.Write(context.Background(), func(tx *sql.Tx) error {
		var exists int
		tx.QueryRow(`SELECT 1 FROM users WHERE username=? COLLATE NOCASE`, username).Scan(&exists)
		if exists == 1 {
			return ErrUserExists
		}
		return tx.QueryRow(`INSERT INTO users(username, password_hash, is_admin, created_at) VALUES(?,?,?,?) RETURNING id`,
			username, passwordHash, adminInt, now).Scan(&id)
	})
	if err != nil {
		return nil, err
	}
	return s.UserByID(id)
}

func (s *Store) SetUserPassword(userID int64, passwordHash string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE users SET password_hash=? WHERE id=?`, passwordHash, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		_, err = tx.Exec(`DELETE FROM sessions WHERE user_id=?`, userID)
		return err
	})
}

func (s *Store) SetUserAdmin(userID int64, isAdmin bool) error {
	adminInt := 0
	if isAdmin {
		adminInt = 1
	}
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		var cur int
		if err := tx.QueryRow(`SELECT is_admin FROM users WHERE id=?`, userID).Scan(&cur); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if cur == 1 && !isAdmin {
			var admins int
			tx.QueryRow(`SELECT count(*) FROM users WHERE is_admin=1`).Scan(&admins)
			if admins <= 1 {
				return ErrLastAdmin
			}
		}
		_, err := tx.Exec(`UPDATE users SET is_admin=? WHERE id=?`, adminInt, userID)
		return err
	})
}

func (s *Store) SetUserUsername(userID int64, username string) error {
	username = strings.TrimSpace(username)
	if !ValidUsername(username) {
		return errors.New("invalid username")
	}
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		var other int64
		if err := tx.QueryRow(`SELECT id FROM users WHERE username=? COLLATE NOCASE AND id!=?`, username, userID).Scan(&other); err == nil {
			return ErrUserExists
		}
		res, err := tx.Exec(`UPDATE users SET username=? WHERE id=?`, username, userID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) SetUserPublic(userID int64, public bool) error {
	v := 0
	if public {
		v = 1
	}
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE users SET public=? WHERE id=?`, v, userID)
		return err
	})
}

func (s *Store) SetUserTimezone(userID int64, tz string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE users SET timezone=? WHERE id=?`, strings.TrimSpace(tz), userID)
		return err
	})
}

func (s *Store) SetUserRelay(userID int64, enabled *bool, relayURL, relayToken *string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		if enabled != nil {
			v := 0
			if *enabled {
				v = 1
			}
			if _, err := tx.Exec(`UPDATE users SET relay_enabled=? WHERE id=?`, v, userID); err != nil {
				return err
			}
		}
		if relayURL != nil {
			if _, err := tx.Exec(`UPDATE users SET relay_url=? WHERE id=?`, strings.TrimSpace(*relayURL), userID); err != nil {
				return err
			}
		}
		if relayToken != nil {
			if _, err := tx.Exec(`UPDATE users SET relay_token=? WHERE id=?`, strings.TrimSpace(*relayToken), userID); err != nil {
				return err
			}
		}
		return nil
	})
}

// SetUserRelayEdits chooses whether edited and deleted listens are also changed
// on the relay target. Switching it off drops the changes that have not begun.
func (s *Store) SetUserRelayEdits(userID int64, on bool) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE users SET relay_edits=? WHERE id=?`, on, userID)
		if err == nil && !on {
			_, err = tx.Exec(`DELETE FROM relay_queue WHERE user_id=? AND kind='edit' AND json_extract(payload,'$.msid') IS NULL`, userID)
		}
		return err
	})
}

func (s *Store) SetUserLatestImport(userID int64, ts int64) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE users SET latest_import=? WHERE id=?`, ts, userID)
		return err
	})
}

// DeleteUser removes an account and all of its listens, tokens, sessions,
// imports, and relay items.
func (s *Store) DeleteUser(ctx context.Context, userID int64) error {
	return s.Write(ctx, func(tx *sql.Tx) error {
		var isAdmin int
		if err := tx.QueryRowContext(ctx, `SELECT is_admin FROM users WHERE id=?`, userID).Scan(&isAdmin); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if isAdmin == 1 {
			var admins int
			tx.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE is_admin=1`).Scan(&admins)
			if admins <= 1 {
				return ErrLastAdmin
			}
		}
		// Delete listens first so triggers cleanly decrement global catalog plays.
		if _, err := tx.ExecContext(ctx, `DELETE FROM listens WHERE user_id=?`, userID); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id=?`, userID)
		return err
	})
}

// Keep preferences when a module is temporarily disabled.
func (s *Store) UserHome(userID int64) string {
	var module string
	s.db.QueryRow("SELECT module FROM user_home WHERE user_id=?", userID).Scan(&module)
	return module
}

func (s *Store) SetUserHome(userID int64, module string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_home(user_id,module) VALUES(?,?)
   ON CONFLICT(user_id) DO UPDATE SET module=excluded.module`, userID, module)
		return err
	})
}

type Languages struct {
	Wikipedia string
	TMDB      string
}

func (s *Store) UserLanguages(uid int64) Languages {
	var l Languages
	s.db.QueryRow("SELECT wikipedia,tmdb FROM user_languages WHERE user_id=?", uid).Scan(&l.Wikipedia, &l.TMDB)
	return l
}

// Missing fields preserve the preference of a disabled module.
func (s *Store) SetUserLanguages(uid int64, wiki, tmdb *string) error {
	return s.Write(context.Background(), func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO user_languages(user_id,wikipedia,tmdb) VALUES(?,coalesce(?,''),coalesce(?,''))
 ON CONFLICT(user_id) DO UPDATE SET wikipedia=coalesce(?,wikipedia),tmdb=coalesce(?,tmdb)`, uid, wiki, tmdb, wiki, tmdb)
		return err
	})
}
