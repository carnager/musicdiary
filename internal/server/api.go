package server

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/backup"
	"musicdiary/internal/enrich"
	"musicdiary/internal/importer"
	"musicdiary/internal/lb"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
)

var wikiLangRe = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)
var tmdbLangRe = regexp.MustCompile(`^[a-z]{2}(-[a-z]{2})?$`)

func validateHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func normalizeRelayURL(u string) string {
	u = strings.TrimRight(strings.TrimSpace(u), "/")
	if u == "" {
		u = relay.DefaultURL
	}
	return strings.TrimSuffix(u, "/1")
}

func (s *Server) routes() {
	m := s.mux
	// session
	m.HandleFunc("GET /api/me", s.handleMe)
	m.HandleFunc("POST /api/login", s.handleLogin)
	m.HandleFunc("POST /api/logout", s.handleLogout)

	// shared account settings
	m.HandleFunc("GET /api/settings", s.account(s.handleSettings))
	m.HandleFunc("PUT /api/settings", s.account(s.handleSaveSettings))
	// user management (admin-only)
	m.HandleFunc("GET /api/users", s.sysAdmin(s.handleUsers))
	m.HandleFunc("POST /api/users", s.sysAdmin(s.handleCreateUser))
	m.HandleFunc("PUT /api/users/{id}", s.sysAdmin(s.handleUpdateUser))
	m.HandleFunc("DELETE /api/users/{id}", s.sysAdmin(s.handleDeleteUser))
	m.HandleFunc("GET /api/backups", s.sysAdmin(s.handleBackups))
	m.HandleFunc("POST /api/backups", s.sysAdmin(s.handleBackup))
	m.HandleFunc("GET /api/backups/{name}", s.sysAdmin(s.handleBackupFile))

	m.HandleFunc("GET /api/diary", s.account(s.handleDiary))
	m.HandleFunc("GET /api/diary/days", s.account(s.handleJournal))
	m.HandleFunc("GET /api/", http.NotFound)
	m.HandleFunc("GET /trakt/", http.NotFound)
	m.HandleFunc("GET /1/", http.NotFound)
	m.HandleFunc("GET /", s.serveStatic)
}

func (s *Server) musicRoutes() {
	m := s.mux
	// listens
	m.HandleFunc("GET /api/listens", s.read(s.handleListens))
	m.HandleFunc("POST /api/listens", s.write(s.handleAddListens))
	m.HandleFunc("PATCH /api/listens", s.write(s.handleEditListens))
	m.HandleFunc("DELETE /api/listens", s.write(s.handleDeleteListens))
	m.HandleFunc("PATCH /api/listens/{id}", s.write(s.handleEditListen))
	m.HandleFunc("DELETE /api/listens/{id}", s.write(s.handleDeleteListen))
	m.HandleFunc("GET /api/now-playing", s.read(s.handleNowPlaying))
	m.HandleFunc("POST /api/now-playing", s.write(s.handleSetNowPlaying))

	// stats
	m.HandleFunc("GET /api/stats/overview", s.read(s.handleOverview))
	m.HandleFunc("GET /api/stats/top/{kind}", s.read(s.handleTop))
	m.HandleFunc("GET /api/stats/timeline", s.read(s.handleTimeline))
	m.HandleFunc("GET /api/stats/clock", s.read(s.handleClock))
	m.HandleFunc("GET /api/stats/discoveries", s.read(s.handleDiscoveries))
	m.HandleFunc("GET /api/stats/insights", s.read(s.handleInsights))
	m.HandleFunc("GET /api/stats/milestones", s.read(s.handleMilestones))
	m.HandleFunc("GET /api/stats/report", s.read(s.handleReport))
	m.HandleFunc("GET /api/tags/{tag}", s.read(s.handleTag))
	m.HandleFunc("GET /api/export", s.read(s.handleExport))

	// artists, albums, tracks
	m.HandleFunc("GET /api/artists/{id}", s.read(s.handleArtist))
	m.HandleFunc("GET /api/artists/{id}/bio", s.account(s.handleBiography))
	m.HandleFunc("GET /api/artists/{id}/tracks", s.read(s.handleArtistTracks))
	m.HandleFunc("GET /api/albums/{id}", s.read(s.handleAlbum))
	m.HandleFunc("GET /api/tracks/{id}", s.read(s.handleTrack))
	m.HandleFunc("POST /api/artists/{id}/refresh", s.write(s.handleRefresh("artist")))
	m.HandleFunc("GET /api/albums/{id}/tracklist", s.write(s.handleTracklist))
	m.HandleFunc("POST /api/albums/{id}/refresh", s.write(s.handleRefresh("album")))
	m.HandleFunc("GET /api/search", s.read(s.handleSearch))

	// loved
	m.HandleFunc("GET /api/loved", s.read(s.handleLoved))
	m.HandleFunc("PUT /api/tracks/{id}/love", s.write(s.handleLove(true)))
	m.HandleFunc("DELETE /api/tracks/{id}/love", s.write(s.handleLove(false)))

	// imports
	m.HandleFunc("GET /api/imports", s.account(s.handleJobs))
	m.HandleFunc("POST /api/imports/lastfm", s.account(s.handleImportLastFM))
	m.HandleFunc("POST /api/imports/listenbrainz", s.account(s.handleImportLB))
	m.HandleFunc("POST /api/imports/file", s.account(s.handleImportFile))
	m.HandleFunc("DELETE /api/imports/{id}", s.account(s.handleCancelImport))

	m.HandleFunc("GET /api/tokens", s.account(s.handleTokens))
	m.HandleFunc("POST /api/tokens", s.account(s.handleCreateToken))
	m.HandleFunc("DELETE /api/tokens/{token}", s.account(s.handleDeleteToken))
	m.HandleFunc("GET /api/enrich", s.read(s.handleEnrichStatus))
	m.HandleFunc("POST /api/enrich/retry", s.sysAdmin(s.handleEnrichRetry))
	m.HandleFunc("GET /api/relay", s.account(s.handleRelayStatus))
	m.HandleFunc("POST /api/relay/test", s.account(s.handleRelayTest))
	m.HandleFunc("POST /api/relay/retry", s.account(s.handleRelayRetry))
	m.HandleFunc("DELETE /api/relay/queue", s.account(s.handleRelayClear))

	// images & public badges
	m.HandleFunc("GET /img/{kind}/{id}", s.handleImage)
	m.HandleFunc("GET /u/{user}/badge/{spec}", s.handleBadge)

	s.lbRoutes()
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, _ := s.resolveActor(r)
	name := strings.TrimSpace(r.URL.Query().Get("user"))
	videoProfile := name != "" && r.URL.Query().Get("module") == "video"
	var target *store.User
	if videoProfile {
		if s.video != nil {
			target = s.video.PublicUser(name)
		}
	} else {
		target, _, _ = s.resolveReadTarget(r, actor)
	}

	out := map[string]any{
		"authenticated": actor != nil,
		"can_read":      target != nil,
	}
	if actor != nil {
		if s.Enabled("music") {
			n, _ := s.st.ListenCount(r.Context(), actor.ID)
			out["listens"] = n
			// The journal is worth a menu item once there is something to combine.
			out["journal"] = n > 0 && s.video != nil && s.video.HasWatches(r.Context(), actor.ID)
		}
		out["modules"] = s.modules
		out["home_module"] = s.homeModule(actor.ID)
		langs := s.st.UserLanguages(actor.ID)
		out["tmdb_language"] = langs.TMDB
		out["wikipedia_language"] = langs.Wikipedia
		if s.Enabled("video") {
			out["tmdb_configured"] = s.st.Setting("tmdb_token") != ""
		}
		out["password_set"] = actor.PasswordSet()
		out["multi_user"] = s.st.UserCount() > 1
		out["username"] = actor.Username
		out["is_admin"] = actor.IsAdmin
		out["public"] = actor.Public
		out["version"] = s.version
		out["timezone"] = s.st.UserLocation(actor.ID).String()
	}
	if videoProfile && target != nil {
		out["viewing"] = map[string]any{"username": target.Username, "module": "video"}
	} else if s.Enabled("music") && name != "" && target != nil {
		n, _ := s.st.ListenCount(r.Context(), target.ID)
		out["viewing"] = map[string]any{
			"username": target.Username,
			"public":   target.Public,
			"listens":  n,
			"timezone": s.st.UserLocation(target.ID).String(),
		}
	}
	writeJSON(w, 200, out)
}

// ---- listens ---------------------------------------------------------------

// listenFilter reads the filters shared by the listens page and its export.
// Dates come as a period (see ParseRange) or as open-ended from/to days.
func (s *Server) listenFilter(r *http.Request) (store.ListenQuery, store.Range, error) {
	u := targetFrom(r)
	p := r.URL.Query()
	q := store.ListenQuery{
		UserID:   u.ID,
		ArtistID: qInt(r, "artist_id", 0),
		AlbumID:  qInt(r, "album_id", 0),
		TrackID:  qInt(r, "track_id", 0),
		Search:   p.Get("q"),
	}
	rg := store.Range{Period: "all", Label: "All time"}
	switch p.Get("order") {
	case "", "desc":
	case "asc":
		q.Ascending = true
	default:
		return q, rg, errors.New("order must be asc or desc")
	}
	from, to := strings.TrimSpace(p.Get("from")), strings.TrimSpace(p.Get("to"))
	period := p.Get("period")
	if period != "" && period != "all" && (period != "custom" || from != "" && to != "") {
		rg, err := s.st.ParseRange(u.ID, period, p.Get("date"), from, to)
		if err != nil {
			return q, rg, err
		}
		q.Min, q.Max = rg.From, rg.To
		return q, rg, nil
	}
	if period == "all" {
		return q, rg, nil
	}
	loc := s.st.UserLocation(u.ID)
	var labels []string
	if from != "" {
		t, err := time.ParseInLocation(time.DateOnly, from, loc)
		if err != nil {
			return q, rg, errors.New("bad from date (expected YYYY-MM-DD)")
		}
		q.Min = t.Unix()
		labels = append(labels, "from "+t.Format("2 Jan 2006"))
	}
	if to != "" {
		t, err := time.ParseInLocation(time.DateOnly, to, loc)
		if err != nil {
			return q, rg, errors.New("bad to date (expected YYYY-MM-DD)")
		}
		q.Max = t.AddDate(0, 0, 1).Unix()
		labels = append(labels, "until "+t.Format("2 Jan 2006"))
	}
	if len(labels) > 0 {
		rg = store.Range{Period: "custom", From: q.Min, To: q.Max, Label: strings.Join(labels, " ")}
		if from == to {
			rg.Label = strings.TrimPrefix(labels[0], "from ")
		}
	}
	return q, rg, nil
}

func (s *Server) handleListens(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	limit := int(qInt(r, "limit", 50))
	if limit < 1 || limit > 1000 {
		limit = 50
	}
	before := qInt(r, "before", 0)
	beforeID := qInt(r, "before_id", 0)
	after := qInt(r, "after", 0)
	afterID := qInt(r, "after_id", 0)
	q, rg, err := s.listenFilter(r)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	q.Limit = limit + 1
	if after > 0 {
		if afterID > 0 {
			q.CursorAfter, q.CursorAfterID = after, afterID
		} else {
			q.Min = max(q.Min, after)
		}
	}
	if before > 0 {
		if beforeID > 0 {
			q.CursorBefore, q.CursorBeforeID = before, beforeID
		} else if q.Max == 0 || before < q.Max {
			q.Max = before
		}
	}

	out := map[string]any{"range": rg}
	if q.ArtistID > 0 {
		a, err := s.st.Artist(r.Context(), u.ID, q.ArtistID)
		if err != nil {
			serverError(w, err)
			return
		}
		a.Info = nil
		out["artist"] = a
	}
	if q.AlbumID > 0 {
		al, err := s.st.Album(r.Context(), u.ID, q.AlbumID)
		if err != nil {
			serverError(w, err)
			return
		}
		al.Info = nil
		out["album"] = al
	}
	if q.TrackID > 0 {
		tr, err := s.st.Track(r.Context(), u.ID, q.TrackID)
		if err != nil {
			serverError(w, err)
			return
		}
		out["track"] = tr
	}

	ls, err := s.st.Listens(r.Context(), q)
	if err != nil {
		serverError(w, err)
		return
	}
	hasMore := len(ls) > limit
	if hasMore {
		ls = ls[:limit]
	}
	total, err := s.st.CountListens(r.Context(), q)
	if err != nil {
		serverError(w, err)
		return
	}
	out["listens"] = ls
	out["total"] = total
	out["has_more"] = hasMore
	writeJSON(w, 200, out)
}

func (s *Server) handleAddListens(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	body, err := io.ReadAll(io.LimitReader(r.Body, 32<<20))
	if err != nil {
		apiError(w, 400, "bad body")
		return
	}
	var ins []store.ListenInput
	if t := strings.TrimSpace(string(body)); strings.HasPrefix(t, "[") {
		err = json.Unmarshal(body, &ins)
	} else {
		var one store.ListenInput
		err = json.Unmarshal(body, &one)
		ins = []store.ListenInput{one}
	}
	if err != nil {
		apiError(w, 400, "invalid JSON: "+err.Error())
		return
	}
	for i := range ins {
		ins[i].Source = "api"
		if err := ins[i].Clean(); err != nil {
			apiError(w, 400, fmt.Sprintf("listen %d: %v", i, err))
			return
		}
	}
	n, err := s.st.AddListens(r.Context(), u.ID, ins)
	if err != nil {
		serverError(w, err)
		return
	}
	s.st.SettleNowPlaying(r.Context(), u.ID, ins)
	rl := make([]relay.Listen, len(ins))
	for i, in := range ins {
		rl[i] = relay.FromInput(in)
	}
	s.rel.Enqueue(r.Context(), u.ID, rl)
	s.enr.Wake()
	writeJSON(w, 200, map[string]any{"accepted": n, "duplicates": len(ins) - n})
}

func (s *Server) handleDeleteListen(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	found, err := s.st.DeleteListen(r.Context(), u.ID, id)
	if err != nil {
		serverError(w, err)
		return
	}
	if !found {
		apiError(w, 404, "not found")
		return
	}
	s.rel.Wake()
	writeJSON(w, 200, map[string]any{"ok": true})
}

// maxEdits bounds one bulk change, which holds the write lock.
const maxEdits = 5000

func (s *Server) editListens(w http.ResponseWriter, r *http.Request, edits []store.ListenEdit) {
	if len(edits) == 0 || len(edits) > maxEdits {
		apiError(w, 400, fmt.Sprintf("expected 1 to %d listens", maxEdits))
		return
	}
	switch n, err := s.st.EditListens(r.Context(), actorFrom(r).ID, edits); {
	case err == nil:
		s.rel.Wake()
		s.enr.Wake()
		writeJSON(w, 200, map[string]any{"updated": n})
	case errors.Is(err, store.ErrBadListenTime), errors.Is(err, store.ErrBadListenName):
		apiError(w, 400, err.Error())
	case errors.Is(err, store.ErrListenConflict):
		apiError(w, 409, err.Error())
	default:
		serverError(w, err)
	}
}

func (s *Server) handleEditListen(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	var edit store.ListenEdit
	if !ok || decodeBody(r, &edit) != nil {
		apiError(w, 400, "expected listened_at, artist, track or album")
		return
	}
	edit.ID = id
	s.editListens(w, r, []store.ListenEdit{edit})
}

func (s *Server) handleEditListens(w http.ResponseWriter, r *http.Request) {
	var edits []store.ListenEdit
	if decodeBody(r, &edits) != nil {
		apiError(w, 400, "expected a list of listens with id and changes")
		return
	}
	s.editListens(w, r, edits)
}

func (s *Server) handleDeleteListens(w http.ResponseWriter, r *http.Request) {
	var body struct {
		IDs []int64 `json:"ids"`
	}
	if decodeBody(r, &body) != nil || len(body.IDs) == 0 || len(body.IDs) > maxEdits {
		apiError(w, 400, fmt.Sprintf("expected 1 to %d ids", maxEdits))
		return
	}
	n, err := s.st.DeleteListens(r.Context(), actorFrom(r).ID, body.IDs)
	if err != nil {
		serverError(w, err)
		return
	}
	s.rel.Wake()
	writeJSON(w, 200, map[string]any{"deleted": n})
}

func (s *Server) handleNowPlaying(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	np, err := s.st.NowPlaying(r.Context(), u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"playing": np})
}

func (s *Server) enrichNowPlaying(ctx context.Context, userID int64) {
	np, err := s.st.NowPlaying(ctx, userID)
	if err != nil || np == nil {
		return
	}
	if np.AlbumID > 0 {
		if _, enriched, exists := s.st.Image("album", np.AlbumID); exists && !enriched {
			s.enr.Request("album", np.AlbumID)
		}
	}
	if np.ArtistID > 0 {
		if _, enriched, exists := s.st.Image("artist", np.ArtistID); exists && !enriched {
			s.enr.Request("artist", np.ArtistID)
		}
	}
}

func (s *Server) handleSetNowPlaying(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	var in store.ListenInput
	if err := decodeBody(r, &in); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	if err := s.st.SetNowPlaying(r.Context(), u.ID, in); err != nil {
		apiError(w, 400, err.Error())
		return
	}
	s.enrichNowPlaying(r.Context(), u.ID)
	s.rel.NowPlaying(u.ID, relay.FromInput(in).TrackMetadata)
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---- stats -----------------------------------------------------------------

func (s *Server) handleOverview(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		return s.st.Overview(r.Context(), u.ID, rg)
	})
}

func (s *Server) handleTop(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	kind := r.PathValue("kind")
	if kind != "artists" && kind != "albums" && kind != "tracks" {
		apiError(w, 404, "kind must be artists, albums or tracks")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 10))
		if limit < 1 || limit > 500 {
			limit = 10
		}
		offset := int(qInt(r, "offset", 0))
		if offset < 0 {
			offset = 0
		}
		return s.st.Top(r.Context(), u.ID, kind, rg, limit, offset)
	})
}

func (s *Server) handleTimeline(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		unit := r.URL.Query().Get("unit")
		switch unit {
		case "", "hour", "day", "week", "month", "year":
		default:
			return nil, rangeError{fmt.Errorf("bad unit")}
		}
		tl, err := s.st.Timeline(r.Context(), u.ID, rg, unit, "", 0)
		if errors.Is(err, store.ErrRangeTooLarge) {
			return nil, rangeError{err}
		}
		return tl, err
	})
}

func (s *Server) handleClock(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		return s.st.Clock(r.Context(), u.ID, rg)
	})
}

func (s *Server) handleDiscoveries(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFrom(r)
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 24))
		if limit < 1 || limit > 200 {
			limit = 24
		}
		d, err := s.st.Discoveries(r.Context(), u.ID, rg, limit)
		if errors.Is(err, store.ErrRangeTooLarge) {
			return nil, rangeError{err}
		}
		return d, err
	})
}

func (s *Server) rangeFromDefault(r *http.Request, def string) (store.Range, error) {
	q := r.URL.Query()
	period := q.Get("period")
	if period == "" {
		period = def
	}
	var uid int64
	if u := targetFrom(r); u != nil {
		uid = u.ID
	}
	rg, err := s.st.ParseRange(uid, period, q.Get("date"), q.Get("from"), q.Get("to"))
	if err != nil {
		return rg, rangeError{err}
	}
	return rg, nil
}

func (s *Server) entityRangeFrom(r *http.Request) (*store.Range, error) {
	p := r.URL.Query().Get("period")
	if p == "" || p == "all" {
		return nil, nil
	}
	rg, err := s.rangeFrom(r)
	if err != nil {
		return nil, err
	}
	return &rg, nil
}

func (s *Server) handleInsights(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFromDefault(r, "all")
		if err != nil {
			return nil, err
		}
		return s.st.Insights(r.Context(), u.ID, rg)
	})
}

func (s *Server) handleMilestones(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	s.cachedJSON(w, r, func() (any, error) {
		return s.st.Milestones(r.Context(), u.ID)
	})
}

func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	period := strings.TrimSpace(r.URL.Query().Get("period"))
	if period == "" {
		period = "week"
	}
	if period != "week" && period != "month" && period != "year" {
		apiError(w, 400, "report period must be week, month or year")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.st.ParseRange(u.ID, period, r.URL.Query().Get("date"), "", "")
		if err != nil {
			return nil, rangeError{err}
		}
		return s.st.Report(r.Context(), u.ID, rg)
	})
}

func (s *Server) handleTag(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	tag := strings.TrimSpace(r.PathValue("tag"))
	if tag == "" {
		apiError(w, 400, "missing tag")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.rangeFromDefault(r, "all")
		if err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 30))
		if limit < 1 || limit > 200 {
			limit = 30
		}
		return s.st.TagDetail(r.Context(), u.ID, tag, rg, limit)
	})
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "jsonl"
	}
	if format != "jsonl" && format != "csv" && format != "zip" {
		apiError(w, 400, "format must be jsonl, csv or zip")
		return
	}
	q, _, err := s.listenFilter(r)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	loc := s.st.UserLocation(u.ID)

	name := "musicdiary-listens"
	if format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.csv"`)
		cw := csv.NewWriter(w)
		cw.Write([]string{"listened_at", "timestamp", "artist", "track", "album", "recording_mbid", "release_mbid", "artist_mbid", "loved", "client"})
		strPtr := func(p *string) string {
			if p == nil {
				return ""
			}
			return *p
		}
		_ = s.st.ExportListens(r.Context(), q, func(l store.Listen) error {
			loved := "0"
			if l.Loved {
				loved = "1"
			}
			return cw.Write([]string{
				strconv.FormatInt(l.ListenedAt, 10),
				time.Unix(l.ListenedAt, 0).In(loc).Format(time.RFC3339),
				l.Artist,
				l.Track,
				l.Album,
				strPtr(l.TrackMBID),
				strPtr(l.AlbumMBID),
				strPtr(l.ArtistMBID),
				loved,
				l.Client,
			})
		})
		cw.Flush()
		return
	}

	if format == "zip" {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", `attachment; filename="musicdiary-music.zip"`)
		s.exportZip(r.Context(), w, q)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.jsonl"`)
	bw := bufio.NewWriter(w)
	_ = s.exportJSONL(r.Context(), bw, q)
	bw.Flush()
}

// exportZip writes listens and loved tracks in the layout of a ListenBrainz
// export, which the importer reads.
func (s *Server) exportZip(ctx context.Context, w io.Writer, q store.ListenQuery) {
	zw := zip.NewWriter(w)
	f, err := zw.Create("listens.jsonl")
	if err == nil {
		err = s.exportJSONL(ctx, f, q)
	}
	if err == nil {
		f, err = zw.Create("feedback.jsonl")
	}
	if err == nil {
		var loved []store.Track
		if loved, _, err = s.st.Loved(ctx, q.UserID, -1, 0); err == nil {
			enc := json.NewEncoder(f)
			for _, t := range loved {
				fb := lb.Feedback{Score: 1, RecordingMSID: t.MSID, TrackMetadata: &lb.TrackMetadata{ArtistName: t.Artist, TrackName: t.Title, ReleaseName: t.Album}}
				if t.LovedAt != nil {
					fb.Created = lb.Timestamp(*t.LovedAt)
				}
				if t.MBID != nil {
					fb.RecordingMBID = *t.MBID
				}
				if err = enc.Encode(fb); err != nil {
					break
				}
			}
		}
	}
	if err != nil {
		// Without its directory the archive cannot pass for a complete one.
		log.Printf("export: %v", err)
		return
	}
	zw.Close()
}

func (s *Server) exportJSONL(ctx context.Context, w io.Writer, q store.ListenQuery) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	return s.st.ExportListens(ctx, q, func(l store.Listen) error {
		meta := map[string]any{
			"artist_name": l.Artist,
			"track_name":  l.Track,
		}
		if l.Album != "" {
			meta["release_name"] = l.Album
		}
		add := map[string]any{}
		if l.TrackMBID != nil && *l.TrackMBID != "" {
			add["recording_mbid"] = *l.TrackMBID
		}
		if l.AlbumMBID != nil && *l.AlbumMBID != "" {
			add["release_mbid"] = *l.AlbumMBID
		}
		if l.ArtistMBID != nil && *l.ArtistMBID != "" {
			add["artist_mbids"] = []string{*l.ArtistMBID}
		}
		if l.DurationMs != nil && *l.DurationMs > 0 {
			add["duration_ms"] = *l.DurationMs
		}
		if l.Client != "" {
			add["submission_client"] = l.Client
		}
		if len(add) > 0 {
			meta["additional_info"] = add
		}
		return enc.Encode(map[string]any{
			"listened_at":    l.ListenedAt,
			"track_metadata": meta,
		})
	})
}

// ---- artists, albums, tracks ----------------------------------------------

func (s *Server) entityExtras(ctx context.Context, userID int64, col string, id int64, rg *store.Range) map[string]any {
	out := map[string]any{}
	if rg != nil {
		out["range"] = rg
		if es, err := s.st.EntityPeriodStats(ctx, userID, col, id, *rg); err == nil {
			out["stats"] = es
		}
		if tl, err := s.st.Timeline(ctx, userID, *rg, "", col, id); err == nil {
			out["timeline"] = tl
		}
	} else {
		out["range"] = store.Range{Period: "all", Label: "All time"}
		if es, err := s.st.EntityStats(ctx, userID, col, id); err == nil {
			out["stats"] = es
		}
		if erg, err := s.st.EntityRange(userID, col, id); err == nil {
			if tl, err := s.st.Timeline(ctx, userID, erg, "", col, id); err == nil {
				out["timeline"] = tl
			}
		}
	}
	q := store.ListenQuery{UserID: userID, Limit: 20}
	if rg != nil {
		q.Min, q.Max = rg.From, rg.To
	}
	switch col {
	case "artist_id":
		q.ArtistID = id
	case "album_id":
		q.AlbumID = id
	case "track_id":
		q.TrackID = id
	}
	if ls, err := s.st.Listens(ctx, q); err == nil {
		out["recent"] = ls
	}
	return out
}

func (s *Server) handleArtist(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		a, err := s.st.Artist(r.Context(), u.ID, id)
		if err != nil {
			return nil, err
		}
		if _, enriched, _ := s.st.ArtistTarget(id); !enriched {
			s.enr.Request("artist", id)
		}
		out := s.entityExtras(r.Context(), u.ID, "artist_id", id, rg)
		out["artist"] = a
		if rg != nil {
			out["albums"], _ = s.st.ArtistAlbumsInRange(r.Context(), u.ID, id, *rg)
			tracks, tracksTotal, _ := s.st.ArtistTracksInRange(r.Context(), u.ID, id, *rg, 50, 0)
			out["tracks"] = tracks
			out["tracks_total"] = tracksTotal
		} else {
			out["albums"], _ = s.st.ArtistAlbums(r.Context(), u.ID, id)
			tracks, tracksTotal, _ := s.st.ArtistTracks(r.Context(), u.ID, id, 50, 0)
			out["tracks"] = tracks
			out["tracks_total"] = tracksTotal
		}
		out["collaborators"], _ = s.st.ArtistCollaborators(r.Context(), u.ID, id, rg, 12)
		_, err = os.Stat(s.enr.ImagePath("artist", id, "bg"))
		out["has_background"] = err == nil
		return out, nil
	})
}

// The shared artist response is cached per profile. A biography override
// belongs to the viewer, including when browsing another user's profile.
func (s *Server) handleBiography(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "private, no-store")
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	uid := actorFrom(r).ID
	a, err := s.st.Artist(r.Context(), uid, id)
	if err != nil {
		serverError(w, err)
		return
	}
	lang := s.st.UserLanguages(uid).Wikipedia
	writeJSON(w, 200, s.enr.Biography(r.Context(), a, lang))
}

func (s *Server) handleArtistTracks(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		if _, err := s.st.Artist(r.Context(), u.ID, id); err != nil {
			return nil, err
		}
		limit := int(qInt(r, "limit", 50))
		if limit < 1 || limit > 500 {
			limit = 50
		}
		offset := int(qInt(r, "offset", 0))
		if offset < 0 {
			offset = 0
		}
		var ts []store.Track
		var total int64
		if rg != nil {
			ts, total, err = s.st.ArtistTracksInRange(r.Context(), u.ID, id, *rg, limit, offset)
		} else {
			ts, total, err = s.st.ArtistTracks(r.Context(), u.ID, id, limit, offset)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"tracks": ts, "total": total}, nil
	})
}

func (s *Server) handleAlbum(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		a, err := s.st.Album(r.Context(), u.ID, id)
		if err != nil {
			return nil, err
		}
		if _, enriched, _ := s.st.AlbumTarget(id); !enriched {
			s.enr.Request("album", id)
		}
		out := s.entityExtras(r.Context(), u.ID, "album_id", id, rg)
		out["album"] = a
		if rg != nil {
			out["tracks"], _ = s.st.AlbumTracksInRange(r.Context(), u.ID, id, *rg)
		} else {
			out["tracks"], _ = s.st.AlbumTracks(r.Context(), u.ID, id)
		}
		return out, nil
	})
}

// handleTracklist returns the album in playing order, for logging it at once.
// Without a match on MusicBrainz it has the tracks of the diary.
func (s *Server) handleTracklist(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	uid := actorFrom(r).ID
	a, err := s.st.Album(r.Context(), uid, id)
	if err != nil {
		serverError(w, err)
		return
	}
	known, err := s.st.AlbumTracks(r.Context(), uid, id)
	if err != nil {
		serverError(w, err)
		return
	}
	tracks, err := s.enr.Tracklist(r.Context(), a, known)
	source := "musicbrainz"
	if err != nil {
		log.Printf("track list of album %d: %v", id, err)
	}
	if len(tracks) == 0 {
		source = "diary"
		for _, t := range known {
			x := enrich.AlbumTrack{Title: t.Title, Artist: t.Artist}
			if t.DurationMs != nil {
				x.DurationMs = *t.DurationMs
			}
			tracks = append(tracks, x)
		}
	}
	writeJSON(w, 200, map[string]any{"source": source, "tracks": tracks})
}

func (s *Server) handleTrack(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	s.cachedJSON(w, r, func() (any, error) {
		rg, err := s.entityRangeFrom(r)
		if err != nil {
			return nil, err
		}
		t, err := s.st.Track(r.Context(), u.ID, id)
		if err != nil {
			return nil, err
		}
		out := s.entityExtras(r.Context(), u.ID, "track_id", id, rg)
		out["track"] = t
		return out, nil
	})
}

func (s *Server) handleRefresh(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, ok := pathID(r)
		if !ok {
			apiError(w, 400, "bad id")
			return
		}
		if err := s.st.ResetEnrichment(kind, id); err != nil {
			serverError(w, err)
			return
		}
		s.enr.Request(kind, id)
		writeJSON(w, 202, map[string]any{"ok": true})
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeJSON(w, 200, store.SearchResult{Artists: []store.Artist{}, Albums: []store.Album{}, Tracks: []store.Track{}})
		return
	}
	limit := int(qInt(r, "limit", 8))
	if limit < 1 || limit > 100 {
		limit = 8
	}
	res, err := s.st.Search(r.Context(), u.ID, q, limit)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, res)
}

// ---- loved -----------------------------------------------------------------

func (s *Server) handleLoved(w http.ResponseWriter, r *http.Request) {
	u := targetFrom(r)
	limit := int(qInt(r, "limit", 50))
	if limit < 1 || limit > 500 {
		limit = 50
	}
	offset := int(qInt(r, "offset", 0))
	if offset < 0 {
		offset = 0
	}
	ts, total, err := s.st.Loved(r.Context(), u.ID, limit, offset)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"tracks": ts, "total": total})
}

func (s *Server) handleLove(loved bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := actorFrom(r)
		id, ok := pathID(r)
		if !ok {
			apiError(w, 400, "bad id")
			return
		}
		if err := s.st.SetLoved(r.Context(), u.ID, id, loved, 0); err != nil {
			serverError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"loved": loved})
	}
}

// ---- imports ---------------------------------------------------------------

func (s *Server) handleJobs(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	jobs, err := s.st.Jobs(u.ID, 20)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"jobs": jobs})
}

type importReq struct {
	User        string `json:"user"`
	Token       string `json:"token"`
	BaseURL     string `json:"base_url"`
	Listens     *bool  `json:"listens"`
	Loved       *bool  `json:"loved"`
	Incremental bool   `json:"incremental"` // only import listens newer than the newest one from this source
	Since       int64  `json:"since"`
}

func (q importReq) flags() (bool, bool) {
	l, v := true, true
	if q.Listens != nil {
		l = *q.Listens
	}
	if q.Loved != nil {
		v = *q.Loved
	}
	return l, v
}

func (s *Server) handleImportLastFM(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	var q importReq
	if err := decodeBody(r, &q); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	l, v := q.flags()
	since := q.Since
	if q.Incremental {
		since = s.st.LatestListen(r.Context(), u.ID, "lastfm")
	}
	id, err := s.imp.StartLastFM(u.ID, importer.LastFMParams{User: q.User, Since: since, Listens: l, Loved: v})
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"job": id})
}

func (s *Server) handleImportLB(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	var q importReq
	if err := decodeBody(r, &q); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	l, v := q.flags()
	since := q.Since
	if q.Incremental {
		since = s.st.LatestListen(r.Context(), u.ID, "listenbrainz")
	}
	id, err := s.imp.StartListenBrainz(u.ID, importer.ListenBrainzParams{User: q.User, Token: q.Token, BaseURL: q.BaseURL, Since: since, Listens: l, Loved: v})
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 202, map[string]any{"job": id})
}

func (s *Server) handleImportFile(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	r.Body = http.MaxBytesReader(w, r.Body, 4<<30)
	mr, err := r.MultipartReader()
	if err != nil {
		apiError(w, 400, "multipart upload with a 'file' field expected")
		return
	}
	for {
		part, err := mr.NextPart()
		if err != nil {
			apiError(w, 400, "no file uploaded")
			return
		}
		if part.FormName() != "file" {
			continue
		}
		os.MkdirAll(s.tmpDir, 0o750)
		f, err := os.CreateTemp(s.tmpDir, "upload-*")
		if err != nil {
			serverError(w, err)
			return
		}
		_, err = io.Copy(f, part)
		f.Close()
		if err != nil {
			os.Remove(f.Name())
			apiError(w, 400, "upload failed: "+err.Error())
			return
		}
		id, err := s.imp.StartFile(u.ID, f.Name(), filepath.Base(part.FileName()))
		if err != nil {
			os.Remove(f.Name())
			serverError(w, err)
			return
		}
		writeJSON(w, 202, map[string]any{"job": id})
		return
	}
}

func (s *Server) handleCancelImport(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	id, _ := pathID(r)
	writeJSON(w, 200, map[string]any{"cancelled": s.imp.Cancel(u.ID, id)})
}

// ---- settings --------------------------------------------------------------

var serverSettingKeys = []string{"lastfm_key", "fanart_key", "wiki_lang", "enrich_disabled", "tmdb_token", backup.KeyDays, backup.KeyKeep}

func boolFlag(b bool) string {
	if b {
		return "1"
	}
	return "0"
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, err := s.st.UserByID(actorFrom(r).ID)
	if err != nil {
		serverError(w, err)
		return
	}
	langs := s.st.UserLanguages(u.ID)
	out := map[string]any{
		"wikipedia_language": langs.Wikipedia,
		"tmdb_language":      langs.TMDB,
		"wikipedia_default":  s.st.Setting("wiki_lang"),
		"username":           u.Username,
		"timezone":           u.Timezone,
		"home_module":        s.homeModule(u.ID),
		"public":             boolFlag(u.Public),
		"password_set":       u.PasswordSet(),
		"is_admin":           u.IsAdmin,
		"multi_user":         s.st.UserCount() > 1,
		"lastfm_configured":  s.st.Setting("lastfm_key") != "",
		relay.KeyEnabled:     boolFlag(u.RelayEnabled),
		relay.KeyURL:         u.RelayURL,
		relay.KeyToken:       u.RelayToken,
		relay.KeyEdits:       boolFlag(u.RelayEdits),
	}
	if s.video != nil {
		out["video_public"] = boolFlag(s.video.Public(u.ID))
		out["video_public_live"] = boolFlag(s.video.PublicLive(u.ID))
	}
	if u.IsAdmin {
		for _, k := range serverSettingKeys {
			if k == "tmdb_token" {
				out["tmdb_configured"] = s.st.Setting(k) != ""
				continue
			}
			out[k] = s.st.Setting(k)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleSaveSettings(w http.ResponseWriter, r *http.Request) {
	u, err := s.st.UserByID(actorFrom(r).ID)
	if err != nil {
		serverError(w, err)
		return
	}
	var body map[string]*string
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	// Reject non-admin attempts to modify server-wide settings.
	if !u.IsAdmin {
		for _, k := range serverSettingKeys {
			if v, ok := body[k]; ok && v != nil {
				apiError(w, 403, "admin access required")
				return
			}
		}
	}
	if v := body["tmdb_token"]; v != nil && (len(*v) > 4096 || strings.ContainsAny(*v, "\r\n")) {
		apiError(w, 400, "Invalid TMDB credential")
		return
	}
	// Validate password change before mutating any settings.
	if pw, ok := body["password"]; ok && pw != nil {
		if len(*pw) > maxPasswordLen {
			apiError(w, 400, "password is too long")
			return
		}
		if *pw == "" && s.st.UserCount() > 1 {
			apiError(w, 400, "cannot remove password when multiple users exist")
			return
		}
		if *pw != "" && len(*pw) < 6 {
			apiError(w, 400, "password must have at least 6 characters")
			return
		}
		if u.PasswordSet() {
			cur := body["current_password"]
			if cur == nil || !checkPassword(u.PasswordHash, *cur) {
				apiError(w, 403, "current password is incorrect")
				return
			}
		}
	}
	// Validate personal fields before applying.
	wiki, tmdb := body["wikipedia_language"], body["tmdb_language"]
	if wiki != nil {
		*wiki = strings.ToLower(strings.TrimSpace(*wiki))
		if *wiki != "" && !wikiLangRe.MatchString(*wiki) {
			apiError(w, 400, "Invalid Wikipedia language code")
			return
		}
	}
	if tmdb != nil {
		*tmdb = strings.ToLower(strings.TrimSpace(*tmdb))
		if *tmdb != "" && !tmdbLangRe.MatchString(*tmdb) {
			apiError(w, 400, "Use a TMDB language such as de or de-DE")
			return
		}
		if lang, region, ok := strings.Cut(*tmdb, "-"); ok {
			*tmdb = lang + "-" + strings.ToUpper(region)
		}
	}
	if home := body["home_module"]; home != nil && !s.Enabled(*home) {
		apiError(w, 400, "Choose an enabled diary")
		return
	}
	if v, ok := body["timezone"]; ok && v != nil {
		val := strings.TrimSpace(*v)
		if val != "" {
			if _, err := time.LoadLocation(val); err != nil {
				apiError(w, 400, "unknown time zone "+val)
				return
			}
		}
	}
	if v, ok := body[relay.KeyURL]; ok && v != nil {
		val := strings.TrimSpace(*v)
		if val != "" && !validateHTTPURL(val) {
			apiError(w, 400, "relay URL must be a valid http:// or https:// URL")
			return
		}
	}
	if v, ok := body["username"]; ok && v != nil {
		val := strings.TrimSpace(*v)
		if !store.ValidUsername(val) {
			apiError(w, 400, "invalid username")
			return
		}
	}
	if u.IsAdmin {
		for k, most := range map[string]int{backup.KeyDays: backup.MaxDays, backup.KeyKeep: backup.MaxKeep} {
			if v := body[k]; v != nil {
				n, err := strconv.Atoi(strings.TrimSpace(*v))
				if err != nil || n < 0 || n > most || n == 0 && k == backup.KeyKeep {
					apiError(w, 400, "Choose how often to back up and how many backups to keep")
					return
				}
			}
		}
		if v, ok := body["wiki_lang"]; ok && v != nil {
			val := strings.ToLower(strings.TrimSpace(*v))
			if val != "" && !wikiLangRe.MatchString(val) {
				apiError(w, 400, "invalid Wikipedia language code")
				return
			}
		}
	}

	// Apply personal settings.
	if v, ok := body["username"]; ok && v != nil {
		if err := s.st.SetUserUsername(u.ID, strings.TrimSpace(*v)); err != nil {
			if errors.Is(err, store.ErrUserExists) {
				apiError(w, 409, err.Error())
				return
			}
			apiError(w, 400, err.Error())
			return
		}
	}
	if wiki != nil || tmdb != nil {
		refresh := s.video != nil && tmdb != nil && s.st.UserLanguages(u.ID).TMDB != *tmdb
		if err := s.st.SetUserLanguages(u.ID, wiki, tmdb); err != nil {
			serverError(w, err)
			return
		}
		if refresh {
			s.video.WakeCalendar()
		}
	}
	if home := body["home_module"]; home != nil {
		if err := s.st.SetUserHome(u.ID, *home); err != nil {
			serverError(w, err)
			return
		}
	}
	if v, ok := body["timezone"]; ok && v != nil {
		if err := s.st.SetUserTimezone(u.ID, strings.TrimSpace(*v)); err != nil {
			serverError(w, err)
			return
		}
	}
	if v, ok := body["public"]; ok && v != nil {
		if err := s.st.SetUserPublic(u.ID, strings.TrimSpace(*v) == "1"); err != nil {
			serverError(w, err)
			return
		}
	}
	if v := body["video_public"]; s.video != nil && v != nil {
		live := body["video_public_live"]
		if err := s.video.SetPublic(u.ID, strings.TrimSpace(*v) == "1", live != nil && *live == "1"); err != nil {
			serverError(w, err)
			return
		}
	}
	var relEn *bool
	var relURL, relTok *string
	if v, ok := body[relay.KeyEnabled]; ok && v != nil {
		b := strings.TrimSpace(*v) == "1"
		relEn = &b
	}
	if v, ok := body[relay.KeyURL]; ok && v != nil {
		s := strings.TrimSpace(*v)
		relURL = &s
	}
	if v, ok := body[relay.KeyToken]; ok && v != nil {
		s := strings.TrimSpace(*v)
		relTok = &s
	}
	if relEn != nil || relURL != nil || relTok != nil {
		if err := s.st.SetUserRelay(u.ID, relEn, relURL, relTok); err != nil {
			serverError(w, err)
			return
		}
	}

	if v := body[relay.KeyEdits]; v != nil {
		if err := s.st.SetUserRelayEdits(u.ID, strings.TrimSpace(*v) == "1"); err != nil {
			serverError(w, err)
			return
		}
	}

	// Apply server-wide settings (admin only).
	if u.IsAdmin {
		for _, k := range serverSettingKeys {
			v, ok := body[k]
			if !ok || v == nil {
				continue
			}
			val := strings.TrimSpace(*v)
			switch k {
			case "wiki_lang":
				val = strings.ToLower(val)
			case "enrich_disabled":
				if val != "1" {
					val = "0"
				}
			}
			if err := s.st.SetSetting(k, val); err != nil {
				serverError(w, err)
				return
			}
		}
	}

	if pw, ok := body["password"]; ok && pw != nil {
		hash := ""
		if *pw != "" {
			hash = HashPassword(*pw)
		}
		if err := s.st.SetUserPassword(u.ID, hash); err != nil {
			serverError(w, err)
			return
		}
		if hash != "" {
			if err := s.setSession(w, r, u.ID); err != nil {
				serverError(w, err)
				return
			}
		}
	}
	s.enr.Wake()
	s.rel.Wake()
	if s.video != nil && (u.IsAdmin && body["tmdb_token"] != nil || body["video_public"] != nil) {
		s.video.WakeNames(0)
	}
	s.handleSettings(w, r)
}

func (s *Server) handleTokens(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u := actorFrom(r)
	ts, err := s.st.Tokens(u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"tokens": ts})
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	var body struct {
		Name string `json:"name"`
	}
	decodeBody(r, &body)
	if body.Name == "" {
		body.Name = "client"
	}
	tok, err := s.st.CreateToken(u.ID, body.Name)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 201, map[string]any{"token": tok, "name": body.Name})
}

func (s *Server) handleDeleteToken(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	if err := s.st.DeleteToken(u.ID, r.PathValue("token")); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *Server) handleEnrichStatus(w http.ResponseWriter, r *http.Request) {
	actor := actorFrom(r)
	worker := s.enr.Status()
	if actor == nil || !actor.IsAdmin {
		delete(worker, "error")
	}
	writeJSON(w, 200, map[string]any{"counts": s.st.EnrichStatus(), "worker": worker})
}

func (s *Server) handleEnrichRetry(w http.ResponseWriter, r *http.Request) {
	if err := s.st.ResetEnrichment("missing", 0); err != nil {
		serverError(w, err)
		return
	}
	s.enr.Wake()
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (s *Server) handleRelayStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u := actorFrom(r)
	writeJSON(w, 200, s.rel.Status(r.Context(), u.ID))
}

// handleRelayTest checks a token, taken from the body or the user's saved settings.
func (s *Server) handleRelayTest(w http.ResponseWriter, r *http.Request) {
	u, err := s.st.UserByID(actorFrom(r).ID)
	if err != nil {
		serverError(w, err)
		return
	}
	var body struct {
		URL   *string `json:"url"`
		Token *string `json:"token"`
	}
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	savedURL := u.RelayURL
	targetURL, tok := savedURL, u.RelayToken
	if body.URL != nil {
		targetURL = strings.TrimSpace(*body.URL)
		if targetURL != "" && !validateHTTPURL(targetURL) {
			apiError(w, 400, "relay URL must be a valid http:// or https:// URL")
			return
		}
		// Never forward the saved relay token to a different server URL.
		if body.Token == nil && normalizeRelayURL(targetURL) != normalizeRelayURL(savedURL) {
			apiError(w, 400, "token is required when testing a different server URL")
			return
		}
	}
	if body.Token != nil {
		tok = strings.TrimSpace(*body.Token)
	}
	if tok == "" {
		apiError(w, 400, "no token")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	user, err := s.rel.Validate(ctx, targetURL, tok)
	if err != nil {
		apiError(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"user_name": user})
}

func (s *Server) handleRelayRetry(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	if err := s.rel.Retry(r.Context(), u.ID); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 202, map[string]any{"ok": true})
}

func (s *Server) handleRelayClear(w http.ResponseWriter, r *http.Request) {
	u := actorFrom(r)
	if err := s.st.ClearRelay(r.Context(), u.ID); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// ---- user management (admin only) ------------------------------------------

func (s *Server) handleUsers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	users, err := s.st.Users()
	if err != nil {
		serverError(w, err)
		return
	}
	type account struct {
		store.User
		VideoPublic bool `json:"video_public"`
	}
	out := make([]account, len(users))
	for i, u := range users {
		out[i] = account{u, s.video != nil && s.video.Public(u.ID)}
	}
	writeJSON(w, 200, map[string]any{"users": out})
}

func (s *Server) handleCreateUser(w http.ResponseWriter, r *http.Request) {
	admin := actorFrom(r)
	if !admin.PasswordSet() {
		apiError(w, 400, "set a password on your admin account before adding users")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		IsAdmin  bool   `json:"is_admin"`
	}
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	body.Username = strings.TrimSpace(body.Username)
	if !store.ValidUsername(body.Username) {
		apiError(w, 400, "invalid username")
		return
	}
	if len(body.Password) < 6 {
		apiError(w, 400, "password must have at least 6 characters")
		return
	}
	if len(body.Password) > maxPasswordLen {
		apiError(w, 400, "password is too long")
		return
	}
	u, err := s.st.CreateUser(body.Username, HashPassword(body.Password), body.IsAdmin)
	if err != nil {
		if errors.Is(err, store.ErrUserExists) {
			apiError(w, 409, err.Error())
			return
		}
		apiError(w, 400, err.Error())
		return
	}
	_, _ = s.st.CreateToken(u.ID, "default")
	writeJSON(w, 201, map[string]any{"user": u})
}

func (s *Server) handleUpdateUser(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	var body struct {
		Password *string `json:"password"`
		IsAdmin  *bool   `json:"is_admin"`
	}
	if err := decodeBody(r, &body); err != nil {
		apiError(w, 400, "invalid JSON")
		return
	}
	if body.Password != nil {
		if len(*body.Password) < 6 {
			apiError(w, 400, "password must have at least 6 characters")
			return
		}
		if len(*body.Password) > maxPasswordLen {
			apiError(w, 400, "password is too long")
			return
		}
	}
	if body.IsAdmin != nil {
		if err := s.st.SetUserAdmin(id, *body.IsAdmin); err != nil {
			if errors.Is(err, store.ErrLastAdmin) {
				apiError(w, 400, err.Error())
				return
			}
			serverError(w, err)
			return
		}
	}
	if body.Password != nil {
		if err := s.st.SetUserPassword(id, HashPassword(*body.Password)); err != nil {
			serverError(w, err)
			return
		}
	}
	u, err := s.st.UserByID(id)
	if err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"user": u})
}

func (s *Server) handleDeleteUser(w http.ResponseWriter, r *http.Request) {
	admin := actorFrom(r)
	id, ok := pathID(r)
	if !ok {
		apiError(w, 400, "bad id")
		return
	}
	if id == admin.ID {
		apiError(w, 400, "cannot delete your own account")
		return
	}
	if err := s.st.DeleteUser(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrLastAdmin) {
			apiError(w, 400, err.Error())
			return
		}
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
