package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// EntityPeriodStats returns stats for an artist, album or track restricted to r.
func (s *Store) EntityPeriodStats(ctx context.Context, userID int64, col string, id int64, r Range) (*EntityStats, error) {
	if col != "artist_id" && col != "album_id" && col != "track_id" {
		return nil, fmt.Errorf("bad column")
	}
	src := "listens"
	if col == "artist_id" {
		src = "listen_artists"
	}
	es := &EntityStats{}
	var first, last sql.NullInt64
	if err := s.db.QueryRowContext(ctx,
		`SELECT count(*), min(listened_at), max(listened_at) FROM `+src+` WHERE user_id=? AND `+col+`=? AND listened_at>=? AND listened_at<?`,
		userID, id, r.From, r.To).Scan(&es.Plays, &first, &last); err != nil {
		return nil, err
	}
	if first.Valid {
		v := first.Int64
		es.FirstListen = &v
	}
	if last.Valid {
		v := last.Int64
		es.LastListen = &v
	}
	var total int64
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To).Scan(&total)
	if total > 0 {
		es.Share = float64(es.Plays) / float64(total)
	}
	if es.Plays > 0 {
		s.db.QueryRowContext(ctx,
			`SELECT count(*)+1 FROM (SELECT `+col+` FROM `+src+` WHERE user_id=? AND listened_at>=? AND listened_at<? AND `+col+` IS NOT NULL GROUP BY `+col+` HAVING count(*) > ?)`,
			userID, r.From, r.To, es.Plays).Scan(&es.Rank)
	}
	var secs sql.NullInt64
	if col == "artist_id" {
		s.db.QueryRowContext(ctx,
			`SELECT sum(coalesce(t.duration_ms, 210000))/1000 FROM listen_artists la JOIN listens l ON l.id=la.listen_id JOIN tracks t ON t.id=l.track_id WHERE la.user_id=? AND la.artist_id=? AND la.listened_at>=? AND la.listened_at<?`,
			userID, id, r.From, r.To).Scan(&secs)
	} else {
		s.db.QueryRowContext(ctx,
			`SELECT sum(coalesce(t.duration_ms, 210000))/1000 FROM listens l JOIN tracks t ON t.id=l.track_id WHERE l.user_id=? AND l.`+col+`=? AND l.listened_at>=? AND l.listened_at<?`,
			userID, id, r.From, r.To).Scan(&secs)
	}
	es.Seconds = secs.Int64

	loc := s.UserLocation(userID)
	months := map[string]int64{}
	rows, err := s.db.QueryContext(ctx, `SELECT listened_at FROM `+src+` WHERE user_id=? AND `+col+`=? AND listened_at>=? AND listened_at<?`, userID, id, r.From, r.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ts int64
	for rows.Next() {
		rows.Scan(&ts)
		k := time.Unix(ts, 0).In(loc).Format("2006-01")
		months[k]++
		if months[k] > es.PeakPlays || (months[k] == es.PeakPlays && k < es.PeakMonth) {
			es.PeakPlays, es.PeakMonth = months[k], k
		}
	}
	return es, rows.Err()
}

// ArtistAlbumsInRange lists an artist's albums played by userID within r.
func (s *Store) ArtistAlbumsInRange(ctx context.Context, userID, artistID int64, r Range) ([]Album, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT al.id,al.title,ar.id,ar.name,al.mbid,al.rg_mbid,count(*) c,min(l.listened_at),max(l.listened_at),al.image IS NOT NULL
		FROM listens l JOIN albums al ON al.id=l.album_id JOIN artists ar ON ar.id=al.artist_id
		WHERE l.user_id=? AND al.artist_id=? AND l.listened_at>=? AND l.listened_at<?
		GROUP BY al.id ORDER BY c DESC, al.title`, userID, artistID, r.From, r.To)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Album{}
	for rows.Next() {
		var a Album
		if err := rows.Scan(&a.ID, &a.Title, &a.ArtistID, &a.Artist, &a.MBID, &a.RGMBID, &a.Plays, &a.FirstListen, &a.LastListen, &a.HasImage); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// ArtistTracksInRange lists tracks credited to artistID played by userID within r.
func (s *Store) ArtistTracksInRange(ctx context.Context, userID, artistID int64, r Range, limit, offset int) ([]Track, int64, error) {
	var total int64
	if err := s.db.QueryRowContext(ctx, `SELECT count(DISTINCT l.track_id) FROM listen_artists la JOIN listens l ON l.id=la.listen_id
		WHERE la.user_id=? AND la.artist_id=? AND la.listened_at>=? AND la.listened_at<?`, userID, artistID, r.From, r.To).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	ts, err := s.scanTracks(ctx, `SELECT t.id,t.title,a.id,t.credit,
		coalesce(max(l.album_id),0),
		t.mbid,t.msid,t.duration_ms,count(*) c,min(l.listened_at),max(l.listened_at),ut.loved_at
		FROM listen_artists la JOIN listens l ON l.id=la.listen_id JOIN tracks t ON t.id=l.track_id JOIN artists a ON a.id=t.artist_id
		LEFT JOIN user_tracks ut ON ut.user_id=la.user_id AND ut.track_id=t.id
		WHERE la.user_id=? AND la.artist_id=? AND la.listened_at>=? AND la.listened_at<?
		GROUP BY t.id ORDER BY c DESC, t.title LIMIT ? OFFSET ?`, userID, artistID, r.From, r.To, limit, offset)
	return ts, total, err
}

// AlbumTracksInRange lists an album's tracks played by userID within r.
func (s *Store) AlbumTracksInRange(ctx context.Context, userID, albumID int64, r Range) ([]Track, error) {
	return s.scanTracks(ctx, `SELECT t.id,t.title,a.id,t.credit,
		l.album_id,
		t.mbid,t.msid,t.duration_ms,count(*) c,min(l.listened_at),max(l.listened_at),ut.loved_at
		FROM listens l JOIN tracks t ON t.id=l.track_id JOIN artists a ON a.id=t.artist_id
		LEFT JOIN user_tracks ut ON ut.user_id=l.user_id AND ut.track_id=t.id
		WHERE l.user_id=? AND l.album_id=? AND l.listened_at>=? AND l.listened_at<?
		GROUP BY t.id ORDER BY c DESC, t.title`, userID, albumID, r.From, r.To)
}

// Collaborator is another artist credited on the same tracks as an artist.
type Collaborator struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	HasImage bool   `json:"has_image"`
	Plays    int64  `json:"plays"`
	Tracks   int64  `json:"tracks"`
}

func (s *Store) ArtistCollaborators(ctx context.Context, userID, artistID int64, r *Range, limit int) ([]Collaborator, error) {
	if limit <= 0 || limit > 50 {
		limit = 12
	}
	q := `SELECT a.id, a.name, a.image IS NOT NULL, count(*) plays, count(DISTINCT l.track_id) tracks
		FROM listen_artists la1
		JOIN listen_artists la2 ON la2.listen_id = la1.listen_id AND la2.artist_id != la1.artist_id
		JOIN listens l ON l.id = la1.listen_id
		JOIN artists a ON a.id = la2.artist_id
		WHERE la1.user_id = ? AND la1.artist_id = ?`
	args := []any{userID, artistID}
	if r != nil {
		q += ` AND la1.listened_at >= ? AND la1.listened_at < ?`
		args = append(args, r.From, r.To)
	}
	q += ` GROUP BY a.id ORDER BY plays DESC, a.name LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Collaborator{}
	for rows.Next() {
		var c Collaborator
		if err := rows.Scan(&c.ID, &c.Name, &c.HasImage, &c.Plays, &c.Tracks); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- Insights: genres, release eras, countries -----------------------------

type artistInfo struct {
	Genres  []string `json:"genres"`
	Tags    []string `json:"tags"`
	Area    string   `json:"area"`
	Country string   `json:"country"`
}

type albumInfo struct {
	Genres []string `json:"genres"`
	Tags   []string `json:"tags"`
	Year   string   `json:"year"`
}

type GenreStat struct {
	Name    string  `json:"name"`
	Plays   int64   `json:"plays"`
	Artists int64   `json:"artists"`
	Share   float64 `json:"share"`
}

type CountryStat struct {
	Name    string `json:"name"`
	Code    string `json:"code,omitempty"`
	Plays   int64  `json:"plays"`
	Artists int64  `json:"artists"`
}

type EraStat struct {
	Year   int   `json:"year"`
	Plays  int64 `json:"plays"`
	Albums int64 `json:"albums"`
}

type DecadeStat struct {
	Decade int    `json:"decade"`
	Label  string `json:"label"`
	Plays  int64  `json:"plays"`
	Albums int64  `json:"albums"`
}

type EraAlbum struct {
	ID       int64  `json:"id"`
	Title    string `json:"title"`
	ArtistID int64  `json:"artist_id"`
	Artist   string `json:"artist"`
	Year     int    `json:"year"`
	Plays    int64  `json:"plays"`
}

type Insights struct {
	Range         Range         `json:"range"`
	TotalListens  int64         `json:"total_listens"`
	Genres        []GenreStat   `json:"genres"`
	Countries     []CountryStat `json:"countries"`
	Decades       []DecadeStat  `json:"decades"`
	Years         []EraStat     `json:"years"`
	AverageYear   int           `json:"average_year,omitempty"`
	OldestAlbum   *EraAlbum     `json:"oldest_album,omitempty"`
	NewestAlbum   *EraAlbum     `json:"newest_album,omitempty"`
	TaggedArtists int64         `json:"tagged_artists"`
	DatedAlbums   int64         `json:"dated_albums"`
}

func parseYear(s string) int {
	if len(s) < 4 {
		return 0
	}
	y, err := strconv.Atoi(s[:4])
	if err != nil || y < 1900 || y > 2100 {
		return 0
	}
	return y
}

func (s *Store) Insights(ctx context.Context, userID int64, r Range) (*Insights, error) {
	in := &Insights{
		Range:     r,
		Genres:    []GenreStat{},
		Countries: []CountryStat{},
		Decades:   []DecadeStat{},
		Years:     []EraStat{},
	}
	if r.Period == "all" {
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=?`, userID).Scan(&in.TotalListens)
	} else {
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To).Scan(&in.TotalListens)
	}

	// 1. Artists -> genres & countries
	var arows *sql.Rows
	var err error
	if r.Period == "all" {
		arows, err = s.db.QueryContext(ctx, `SELECT a.info, ua.plays FROM user_artists ua JOIN artists a ON a.id=ua.artist_id WHERE ua.user_id=? AND ua.plays>0 AND a.info IS NOT NULL`, userID)
	} else {
		arows, err = s.db.QueryContext(ctx, `SELECT a.info, count(*) c
			FROM listen_artists la JOIN artists a ON a.id=la.artist_id
			WHERE la.user_id=? AND la.listened_at>=? AND la.listened_at<? AND a.info IS NOT NULL
			GROUP BY a.id`, userID, r.From, r.To)
	}
	if err != nil {
		return nil, err
	}
	genreMap := map[string]*GenreStat{}
	countryMap := map[string]*CountryStat{}
	for arows.Next() {
		var rawInfo string
		var plays int64
		if err := arows.Scan(&rawInfo, &plays); err != nil {
			arows.Close()
			return nil, err
		}
		var info artistInfo
		if json.Unmarshal([]byte(rawInfo), &info) != nil {
			continue
		}
		src := info.Genres
		if len(src) > 0 {
			in.TaggedArtists++
			seen := map[string]bool{}
			for _, g := range src {
				norm := strings.ToLower(strings.TrimSpace(g))
				if norm == "" || seen[norm] {
					continue
				}
				seen[norm] = true
				st := genreMap[norm]
				if st == nil {
					st = &GenreStat{Name: norm}
					genreMap[norm] = st
				}
				st.Plays += plays
				st.Artists++
			}
		}
		area := strings.TrimSpace(info.Area)
		code := strings.TrimSpace(info.Country)
		if area == "" {
			area = code
		}
		if area != "" {
			key := strings.ToLower(area)
			cs := countryMap[key]
			if cs == nil {
				cs = &CountryStat{Name: area, Code: code}
				countryMap[key] = cs
			} else if cs.Code == "" && code != "" {
				cs.Code = code
			}
			cs.Plays += plays
			cs.Artists++
		}
	}
	arows.Close()

	for _, g := range genreMap {
		if in.TotalListens > 0 {
			g.Share = float64(g.Plays) / float64(in.TotalListens)
		}
		in.Genres = append(in.Genres, *g)
	}
	sort.Slice(in.Genres, func(i, j int) bool {
		if in.Genres[i].Plays != in.Genres[j].Plays {
			return in.Genres[i].Plays > in.Genres[j].Plays
		}
		return in.Genres[i].Name < in.Genres[j].Name
	})
	if len(in.Genres) > 36 {
		in.Genres = in.Genres[:36]
	}

	for _, c := range countryMap {
		in.Countries = append(in.Countries, *c)
	}
	sort.Slice(in.Countries, func(i, j int) bool {
		if in.Countries[i].Plays != in.Countries[j].Plays {
			return in.Countries[i].Plays > in.Countries[j].Plays
		}
		return in.Countries[i].Name < in.Countries[j].Name
	})
	if len(in.Countries) > 20 {
		in.Countries = in.Countries[:20]
	}

	// 2. Albums -> release years & decades
	var alrows *sql.Rows
	if r.Period == "all" {
		alrows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, al.info, ua.plays
			FROM user_albums ua JOIN albums al ON al.id=ua.album_id JOIN artists ar ON ar.id=al.artist_id
			WHERE ua.user_id=? AND ua.plays>0 AND al.info IS NOT NULL`, userID)
	} else {
		alrows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, al.info, count(*) c
			FROM listens l JOIN albums al ON al.id=l.album_id JOIN artists ar ON ar.id=al.artist_id
			WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? AND al.info IS NOT NULL
			GROUP BY al.id`, userID, r.From, r.To)
	}
	if err != nil {
		return nil, err
	}
	yearMap := map[int]*EraStat{}
	decMap := map[int]*DecadeStat{}
	var yearSum, yearPlays int64
	for alrows.Next() {
		var al EraAlbum
		var rawInfo string
		if err := alrows.Scan(&al.ID, &al.Title, &al.ArtistID, &al.Artist, &rawInfo, &al.Plays); err != nil {
			alrows.Close()
			return nil, err
		}
		var info albumInfo
		if json.Unmarshal([]byte(rawInfo), &info) != nil {
			continue
		}
		yr := parseYear(info.Year)
		if yr == 0 {
			continue
		}
		al.Year = yr
		in.DatedAlbums++
		yearSum += int64(yr) * al.Plays
		yearPlays += al.Plays

		ys := yearMap[yr]
		if ys == nil {
			ys = &EraStat{Year: yr}
			yearMap[yr] = ys
		}
		ys.Plays += al.Plays
		ys.Albums++

		dec := (yr / 10) * 10
		ds := decMap[dec]
		if ds == nil {
			ds = &DecadeStat{Decade: dec, Label: fmt.Sprintf("%ds", dec)}
			decMap[dec] = ds
		}
		ds.Plays += al.Plays
		ds.Albums++

		if in.OldestAlbum == nil || yr < in.OldestAlbum.Year || (yr == in.OldestAlbum.Year && al.Plays > in.OldestAlbum.Plays) {
			cp := al
			in.OldestAlbum = &cp
		}
		if in.NewestAlbum == nil || yr > in.NewestAlbum.Year || (yr == in.NewestAlbum.Year && al.Plays > in.NewestAlbum.Plays) {
			cp := al
			in.NewestAlbum = &cp
		}
	}
	alrows.Close()

	if yearPlays > 0 {
		in.AverageYear = int(math.Round(float64(yearSum) / float64(yearPlays)))
	}
	for _, d := range decMap {
		in.Decades = append(in.Decades, *d)
	}
	sort.Slice(in.Decades, func(i, j int) bool { return in.Decades[i].Decade < in.Decades[j].Decade })

	if len(yearMap) > 0 {
		minY, maxY := 9999, 0
		for yr := range yearMap {
			if yr < minY {
				minY = yr
			}
			if yr > maxY {
				maxY = yr
			}
		}
		for yr := minY; yr <= maxY; yr++ {
			if ys, ok := yearMap[yr]; ok {
				in.Years = append(in.Years, *ys)
			} else {
				in.Years = append(in.Years, EraStat{Year: yr})
			}
		}
	}
	return in, nil
}

// --- Tag detail ------------------------------------------------------------

type TagDetail struct {
	Tag          string    `json:"tag"`
	Range        Range     `json:"range"`
	Plays        int64     `json:"plays"`
	Share        float64   `json:"share"`
	ArtistsTotal int       `json:"artists_total"`
	AlbumsTotal  int       `json:"albums_total"`
	Artists      []TopItem `json:"artists"`
	Albums       []TopItem `json:"albums"`
}

func hasTag(list []string, target string) bool {
	for _, s := range list {
		if strings.ToLower(strings.TrimSpace(s)) == target {
			return true
		}
	}
	return false
}

func (s *Store) TagDetail(ctx context.Context, userID int64, tag string, r Range, limit int) (*TagDetail, error) {
	norm := strings.ToLower(strings.TrimSpace(tag))
	if norm == "" {
		return nil, ErrNotFound
	}
	if limit <= 0 || limit > 200 {
		limit = 30
	}
	td := &TagDetail{Tag: norm, Range: r, Artists: []TopItem{}, Albums: []TopItem{}}

	var totalListens int64
	if r.Period == "all" {
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=?`, userID).Scan(&totalListens)
	} else {
		s.db.QueryRowContext(ctx, `SELECT count(*) FROM listens WHERE user_id=? AND listened_at>=? AND listened_at<?`, userID, r.From, r.To).Scan(&totalListens)
	}

	var arows *sql.Rows
	var err error
	if r.Period == "all" {
		arows, err = s.db.QueryContext(ctx, `SELECT a.id, a.name, ua.plays, a.image IS NOT NULL, a.info
			FROM user_artists ua JOIN artists a ON a.id=ua.artist_id
			WHERE ua.user_id=? AND ua.plays>0 AND a.info IS NOT NULL`, userID)
	} else {
		arows, err = s.db.QueryContext(ctx, `SELECT a.id, a.name, count(*) c, a.image IS NOT NULL, a.info
			FROM listen_artists la JOIN artists a ON a.id=la.artist_id
			WHERE la.user_id=? AND la.listened_at>=? AND la.listened_at<? AND a.info IS NOT NULL
			GROUP BY a.id`, userID, r.From, r.To)
	}
	if err != nil {
		return nil, err
	}
	matchedArtists := map[int64]bool{}
	allArtists := []TopItem{}
	for arows.Next() {
		var it TopItem
		var rawInfo string
		if err := arows.Scan(&it.ID, &it.Name, &it.Plays, &it.HasImage, &rawInfo); err != nil {
			arows.Close()
			return nil, err
		}
		var info artistInfo
		if json.Unmarshal([]byte(rawInfo), &info) != nil {
			continue
		}
		if hasTag(info.Genres, norm) || hasTag(info.Tags, norm) {
			matchedArtists[it.ID] = true
			td.Plays += it.Plays
			allArtists = append(allArtists, it)
		}
	}
	arows.Close()

	sort.Slice(allArtists, func(i, j int) bool {
		if allArtists[i].Plays != allArtists[j].Plays {
			return allArtists[i].Plays > allArtists[j].Plays
		}
		return allArtists[i].Name < allArtists[j].Name
	})
	td.ArtistsTotal = len(allArtists)
	for i := range allArtists {
		allArtists[i].Rank = i + 1
	}
	if len(allArtists) > limit {
		td.Artists = allArtists[:limit]
	} else {
		td.Artists = allArtists
	}
	if totalListens > 0 {
		td.Share = float64(td.Plays) / float64(totalListens)
		if td.Share > 1 {
			td.Share = 1
		}
	}

	var alrows *sql.Rows
	if r.Period == "all" {
		alrows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, ua.plays, al.image IS NOT NULL, coalesce(al.info,'')
			FROM user_albums ua JOIN albums al ON al.id=ua.album_id JOIN artists ar ON ar.id=al.artist_id
			WHERE ua.user_id=? AND ua.plays>0`, userID)
	} else {
		alrows, err = s.db.QueryContext(ctx, `SELECT al.id, al.title, ar.id, ar.name, count(*) c, al.image IS NOT NULL, coalesce(al.info,'')
			FROM listens l JOIN albums al ON al.id=l.album_id JOIN artists ar ON ar.id=al.artist_id
			WHERE l.user_id=? AND l.listened_at>=? AND l.listened_at<? GROUP BY al.id`, userID, r.From, r.To)
	}
	if err != nil {
		return nil, err
	}
	allAlbums := []TopItem{}
	for alrows.Next() {
		var it TopItem
		var rawInfo string
		if err := alrows.Scan(&it.ID, &it.Name, &it.ArtistID, &it.Artist, &it.Plays, &it.HasImage, &rawInfo); err != nil {
			alrows.Close()
			return nil, err
		}
		match := matchedArtists[it.ArtistID]
		if !match && rawInfo != "" {
			var info albumInfo
			if json.Unmarshal([]byte(rawInfo), &info) == nil {
				match = hasTag(info.Genres, norm) || hasTag(info.Tags, norm)
			}
		}
		if match {
			allAlbums = append(allAlbums, it)
		}
	}
	alrows.Close()

	sort.Slice(allAlbums, func(i, j int) bool {
		if allAlbums[i].Plays != allAlbums[j].Plays {
			return allAlbums[i].Plays > allAlbums[j].Plays
		}
		return allAlbums[i].Name < allAlbums[j].Name
	})
	td.AlbumsTotal = len(allAlbums)
	for i := range allAlbums {
		allAlbums[i].Rank = i + 1
	}
	if len(allAlbums) > limit {
		td.Albums = allAlbums[:limit]
	} else {
		td.Albums = allAlbums
	}
	if td.Plays == 0 && len(allAlbums) > 0 {
		for _, a := range allAlbums {
			td.Plays += a.Plays
		}
		if totalListens > 0 {
			td.Share = float64(td.Plays) / float64(totalListens)
			if td.Share > 1 {
				td.Share = 1
			}
		}
	}
	return td, nil
}

// --- Milestones ------------------------------------------------------------

type Milestone struct {
	Number int64  `json:"number"`
	Listen Listen `json:"listen"`
}

type Milestones struct {
	Total int64       `json:"total"`
	Next  int64       `json:"next"`
	Items []Milestone `json:"items"`
}

var baseMilestones = []int64{1, 100, 500, 1000, 2500, 5000, 10000, 25000, 50000, 75000, 100000}

func (s *Store) Milestones(ctx context.Context, userID int64) (*Milestones, error) {
	total, err := s.ListenCount(ctx, userID)
	if err != nil {
		return nil, err
	}
	ms := &Milestones{Total: total, Items: []Milestone{}}
	var targets []int64
	for _, n := range baseMilestones {
		if n <= total {
			targets = append(targets, n)
		} else if ms.Next == 0 {
			ms.Next = n
		}
	}
	for n := int64(150000); ; n += 50000 {
		if n <= total {
			targets = append(targets, n)
		} else {
			if ms.Next == 0 {
				ms.Next = n
			}
			break
		}
	}
	if ms.Next == 0 {
		ms.Next = 100
	}
	ls := make([]Listen, 0, len(targets))
	nums := make([]int64, 0, len(targets))
	for i := len(targets) - 1; i >= 0; i-- {
		n := targets[i]
		// Find the row first. Skipping n joined rows is several times slower.
		row := s.db.QueryRowContext(ctx, `SELECT `+listenCols+listenJoins+` WHERE l.id=(SELECT id FROM listens WHERE user_id=? ORDER BY listened_at, id LIMIT 1 OFFSET ?)`, userID, n-1)
		l, err := scanListen(row)
		if err != nil {
			continue
		}
		ls = append(ls, l)
		nums = append(nums, n)
	}
	s.attachListenCredits(ctx, ls)
	for i, l := range ls {
		ms.Items = append(ms.Items, Milestone{Number: nums[i], Listen: l})
	}
	return ms, nil
}

// --- Streaming export ------------------------------------------------------

// ExportListens streams listens matching q (ignoring Limit and pagination
// cursors) to fn without buffering the entire result set in memory.
func (s *Store) ExportListens(ctx context.Context, q ListenQuery, fn func(Listen) error) error {
	timeCol, idCol, where, args := listenFilter(q, false)
	joins := listenJoins
	if q.ArtistID > 0 {
		joins = artistListenJoins
	}
	sqlq := "SELECT " + listenCols + joins
	if len(where) > 0 {
		sqlq += " WHERE " + strings.Join(where, " AND ")
	}
	if q.Ascending {
		sqlq += fmt.Sprintf(" ORDER BY %s ASC, %s ASC", timeCol, idCol)
	} else {
		sqlq += fmt.Sprintf(" ORDER BY %s DESC, %s DESC", timeCol, idCol)
	}
	rows, err := s.db.QueryContext(ctx, sqlq, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		l, err := scanListen(rows)
		if err != nil {
			return err
		}
		if err := fn(l); err != nil {
			return err
		}
	}
	return rows.Err()
}
