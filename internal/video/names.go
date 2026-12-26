package video

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"strings"
	"time"
)

// Players may send nothing but an ID. A saved name lets search, exports,
// public profiles and badges show the title without asking TMDB themselves.
func (m Media) nameless() bool {
	if m.Movie != nil {
		return m.Movie.Title == ""
	}
	return m.Episode != nil && (m.Show == nil || m.Show.Title == "" || m.Episode.Number == 0)
}

// publicTitle keeps bare provider IDs off public pages.
func (m Media) publicTitle() string {
	if m.Movie != nil && m.Movie.Title == "" {
		return "Unknown movie"
	}
	if m.Episode != nil && m.Episode.Title == "" && (m.Show == nil || m.Show.Title == "") {
		return "Unknown episode"
	}
	return m.event(0, 0).Title
}

// named adds what TMDB knows. The identity of m must stay the same, because
// it is the key of the stored record.
func (m Media) named(d details) Media {
	fill := Media{Movie: &Item{Title: d.Title, Year: d.Year, IDs: IDs{TMDB: d.ID}}}
	if m.Episode != nil {
		fill = Media{Show: fill.Movie, Episode: &Item{Title: d.EpisodeName, Season: d.Season, Number: d.Number, IDs: IDs{TMDB: d.EpisodeID}}}
	}
	_, key, _ := m.watchKey()
	out := m.merged(fill)
	if _, k, err := out.watchKey(); err == nil && k == key {
		return out
	}
	fill.primary().IDs = IDs{}
	if m.Show != nil {
		fill.Show.IDs = IDs{}
	}
	return m.merged(fill)
}

const (
	nameRetry = 24 * time.Hour
	allUsers  = 0
)

// WakeNames looks for new titles without a name in one account, or in all
// of them when uid is 0.
func (v *Module) WakeNames(uid int64) {
	select {
	case v.names <- uid:
	default:
	}
}

// RunNames saves names and the posters of public badges. It alone uses v.unnamed.
func (v *Module) RunNames(ctx context.Context) {
	ticker := time.NewTicker(time.Hour)
	defer ticker.Stop()
	uid := int64(allUsers)
	for {
		if err := v.lookupNames(ctx, uid); err != nil && ctx.Err() == nil {
			log.Printf("video names: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case uid = <-v.names:
		case <-ticker.C:
			uid = allUsers
		}
	}
}

func (v *Module) lookupNames(ctx context.Context, only int64) error {
	token := v.st.Setting("tmdb_token")
	if token == "" {
		return nil
	}
	users := []int64{only}
	if only == allUsers {
		users = nil
		rows, err := v.st.DB().QueryContext(ctx, "SELECT user_id FROM video_history UNION SELECT user_id FROM video_progress")
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var uid int64
			if err := rows.Scan(&uid); err != nil {
				return err
			}
			users = append(users, uid)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		rows.Close()
	}
	for _, uid := range users {
		if err := v.lookupAccount(ctx, uid, token, only == allUsers); err != nil {
			return err
		}
	}
	return nil
}

func (v *Module) lookupAccount(ctx context.Context, uid int64, token string, full bool) error {
	c, err := v.catalog(ctx, uid, v.st.DB())
	if err != nil {
		return err
	}
	provider := v.provider(uid)
	failures := 0
	// Titles are left alone for a day when TMDB has nothing to add.
	key := func(m Media) string {
		_, key, _ := m.libraryIdentity()
		return key + "|" + provider.lang
	}
	remember := func(m Media) { v.unnamed[key(m)] = time.Now() }
	// lookup reports whether to use the result. An outage ends the pass.
	lookup := func(m Media) (details, bool, error) {
		if time.Since(v.unnamed[key(m)]) < nameRetry {
			return details{}, false, nil
		}
		request, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		d, err := provider.resolve(request, token, m)
		if err == nil {
			if name, ok := strings.CutPrefix(d.Image, "/api/video/poster"); ok {
				_, err = provider.fetch(request, name, "", true)
			}
			if err != nil && !errors.Is(err, errNoMatch) {
				// The name is worth saving without its poster.
				log.Printf("video poster: %v", err)
			}
			failures = 0
			return d, true, nil
		}
		if errors.Is(err, errNoMatch) {
			remember(m)
			return d, false, nil
		}
		if failures++; errors.Is(err, errAuth) || failures >= 3 {
			return d, false, err
		}
		return d, false, nil
	}

	records := map[*title][]*record{}
	var order []*title
	for _, row := range c.rows {
		if row.source != "history" && row.source != "progress" || !row.title.playback.nameless() {
			continue
		}
		if records[row.title] == nil {
			order = append(order, row.title)
		}
		records[row.title] = append(records[row.title], row)
	}
	for _, t := range order {
		d, ok, err := lookup(t.playback)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		if t.playback.named(d).nameless() {
			remember(t.playback)
			continue
		}
		if err := v.saveNames(ctx, uid, records[t], d); err != nil {
			return err
		}
	}
	if !v.Public(uid) {
		return nil
	}

	// Badges draw only saved posters. Fetch the ones they are likely to need.
	shared, err := v.shared(ctx, uid)
	if err != nil {
		return err
	}
	var posters []*title
	for _, row := range shared.rows[:min(len(shared.rows), 10)] {
		posters = append(posters, row.title)
	}
	if v.PublicLive(uid) {
		var id int64
		err := v.st.DB().QueryRowContext(ctx, "SELECT progress_id FROM video_watching WHERE user_id=?", uid).Scan(&id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if c, err = v.catalog(ctx, uid, v.st.DB()); err != nil {
			return err
		}
		if row := c.byRef[(&record{source: "progress", id: id}).ref()]; row != nil {
			posters = append(posters, &title{media: row.title.playback})
		}
	}
	if full {
		loc := v.st.UserLocation(uid)
		now := time.Now().In(loc)
		for _, from := range []int64{0, time.Date(now.Year(), 1, 1, 0, 0, 0, 0, loc).Unix()} {
			ranks := shared.viewing(from, now.Unix()+300, loc, func(*record) int { return 0 }).ranks
			for _, r := range ranks[:min(len(ranks), 25)] {
				posters = append(posters, r.title)
			}
		}
	}
	seen := map[*title]bool{}
	for _, t := range posters {
		t = cmp.Or(t.series, t)
		if seen[t] || t.media.nameless() || provider.cachedPoster(ctx, t) != "" {
			continue
		}
		seen[t] = true
		if d, ok, err := lookup(t.media); err != nil {
			return err
		} else if ok && d.Image == "" {
			remember(t.media)
		}
	}
	return nil
}

func (v *Module) saveNames(ctx context.Context, uid int64, rows []*record, d details) error {
	return v.st.Write(ctx, func(tx *sql.Tx) error {
		for _, r := range rows {
			table := "video_history"
			if r.source == "progress" {
				table = "video_progress"
			}
			var data []byte
			var m Media
			// The entry may be gone or changed since the lookup started.
			err := tx.QueryRow("SELECT media FROM "+table+" WHERE id=? AND user_id=? AND media_key=?", r.id, uid, r.key).Scan(&data)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			if err := json.Unmarshal(data, &m); err != nil {
				return err
			}
			if data, err = json.Marshal(m.named(d)); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE "+table+" SET media=? WHERE id=? AND user_id=?", string(data), r.id, uid); err != nil {
				return err
			}
		}
		return nil
	})
}
