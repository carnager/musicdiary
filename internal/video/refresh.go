package video

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log"
	"time"
)

func (v *Module) updateGuide(ctx context.Context, uid int64, token string, provider *tmdbClient, t *title) (*schedule, error) {
	fresh, err := provider.schedule(ctx, token, t.media)
	if err != nil {
		return nil, err
	}
	data, err := json.Marshal(fresh)
	if err != nil {
		return nil, err
	}
	// Cache writes do not change the watch catalogue or its version.
	_, err = v.st.DB().ExecContext(ctx, `INSERT INTO video_guides(user_id,media_key,updated_at,data) VALUES(?,?,?,?)
 ON CONFLICT(user_id,media_key) DO UPDATE SET updated_at=excluded.updated_at,data=excluded.data
 WHERE excluded.updated_at >= video_guides.updated_at`, uid, provider.guidePrefix()+t.guideKey(), fresh.Updated, string(data))
	return fresh, err
}

// WakeCalendar rechecks only accounts opted into background refresh.
func (v *Module) WakeCalendar() {
	select {
	case v.refresh <- struct{}{}:
	default:
	}
}

// One serial worker shares the interactive client's rate limiter and cache.
// Saving the preference wakes it immediately, even after an idle startup.
func (v *Module) RunCalendar(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	for {
		if err := v.refreshCalendars(ctx); err != nil && ctx.Err() == nil {
			log.Printf("video calendar: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-v.refresh:
		case <-ticker.C:
		}
	}
}

func (v *Module) refreshCalendars(ctx context.Context) error {
	token := v.st.Setting("tmdb_token")
	if token == "" {
		return nil
	}
	rows, err := v.st.DB().QueryContext(ctx, "SELECT user_id FROM video_preferences WHERE auto_calendar=1")
	if err != nil {
		return err
	}
	var users []int64
	for rows.Next() {
		var uid int64
		if err := rows.Scan(&uid); err != nil {
			rows.Close()
			return err
		}
		users = append(users, uid)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, uid := range users {
		c, err := v.catalog(ctx, uid, v.st.DB())
		if err != nil {
			return err
		}
		provider := v.provider(uid)
		failures := 0
		for _, row := range c.tracked(false) {
			t := cmp.Or(row.title.series, row.title)
			// Check the timestamp without decoding the entire account's
			// season data. An interactive refresh may have finished meanwhile.
			var fresh bool
			err := v.st.DB().QueryRowContext(ctx, `SELECT EXISTS(
 SELECT 1 FROM video_guides WHERE user_id=? AND media_key=? AND updated_at>?)`,
				uid, provider.guidePrefix()+t.guideKey(), time.Now().Add(-guideTTL).Unix()).Scan(&fresh)
			if err != nil {
				return err
			}
			if fresh {
				continue
			}
			// A large library may take minutes. Respect changes during this pass.
			prefs, err := v.getPreferences(ctx, uid)
			if err != nil {
				return err
			}
			if !prefs.Calendar || v.st.UserLanguages(uid).TMDB != provider.lang {
				break
			}
			if v.st.Setting("tmdb_token") != token {
				return nil
			}
			request, cancel := context.WithTimeout(ctx, 2*time.Minute)
			_, err = v.updateGuide(request, uid, token, provider, t)
			cancel()
			if err == nil || errors.Is(err, errNoMatch) {
				failures = 0
				continue
			}
			if errors.Is(err, errAuth) {
				return err
			}
			// Back off on service failures. Leave the last successful guide intact.
			failures++
			if failures >= 3 {
				return err
			}
		}
	}
	return nil
}
