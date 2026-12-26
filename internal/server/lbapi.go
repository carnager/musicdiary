package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"musicdiary/internal/lb"
	"musicdiary/internal/relay"
	"musicdiary/internal/store"
)

// ListenBrainz compatible API, so any scrobbler that supports a custom
// ListenBrainz URL (Navidrome, Jellyfin, Web Scrobbler, Pano Scrobbler,
// multi-scrobbler, …) can submit to musicdiary. Point it at
// http(s)://<host>/ (API root) and use a token from Devices.
func (s *Server) lbRoutes() {
	m := s.mux
	m.HandleFunc("OPTIONS /1/", s.lbCORS(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }))
	m.HandleFunc("GET /1/validate-token", s.lbCORS(s.lbValidateToken))
	m.HandleFunc("POST /1/submit-listens", s.lbCORS(s.lbSubmit))
	m.HandleFunc("POST /1/delete-listen", s.lbCORS(s.lbDeleteListen))
	m.HandleFunc("GET /1/user/{user}/listens", s.lbCORS(s.lbListens))
	m.HandleFunc("GET /1/user/{user}/listen-count", s.lbCORS(s.lbListenCount))
	m.HandleFunc("GET /1/user/{user}/playing-now", s.lbCORS(s.lbPlayingNow))
	m.HandleFunc("POST /1/feedback/recording-feedback", s.lbCORS(s.lbFeedback))
	m.HandleFunc("GET /1/feedback/user/{user}/get-feedback", s.lbCORS(s.lbGetFeedback))
	m.HandleFunc("GET /1/stats/user/{user}/{kind}", s.lbCORS(s.lbStats))
	m.HandleFunc("GET /1/latest-import", s.lbCORS(s.lbLatestImport))
	m.HandleFunc("POST /1/latest-import", s.lbCORS(s.lbSetLatestImport))
}

func (s *Server) lbCORS(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Access-Control-Allow-Origin", "*")
		hd.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		hd.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		h(w, r)
	}
}

func lbErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"code": code, "error": msg})
}

// lbTokenUser requires a valid API token (sessions are not accepted here) and
// returns the owning user.
func (s *Server) lbTokenUser(w http.ResponseWriter, r *http.Request) *store.User {
	tok := requestToken(r)
	if tok == "" {
		lbErr(w, 401, "You need to provide an Authorization header.")
		return nil
	}
	u := s.tokenUser(r)
	if u == nil {
		lbErr(w, 401, "Invalid authorization token.")
		return nil
	}
	return u
}

// lbTargetUser resolves {user} for read endpoints. Unauthenticated callers get
// 401 for both nonexistent and private users so private accounts cannot be
// enumerated.
func (s *Server) lbTargetUser(w http.ResponseWriter, r *http.Request) *store.User {
	name := r.PathValue("user")
	actor, _ := s.resolveActor(r)
	u, err := s.st.UserByUsername(name)
	if err == nil && (u.Public || (actor != nil && actor.ID == u.ID)) {
		return u
	}
	if actor == nil {
		lbErr(w, 401, "You need to provide an Authorization header.")
		return nil
	}
	lbErr(w, 404, "Cannot find user: "+name)
	return nil
}

func (s *Server) lbValidateToken(w http.ResponseWriter, r *http.Request) {
	tok := requestToken(r)
	if tok == "" {
		lbErr(w, 400, "You need to provide an Authorization token.")
		return
	}
	u := s.tokenUser(r)
	if u == nil {
		writeJSON(w, 200, map[string]any{"code": 200, "message": "Token invalid.", "valid": false})
		return
	}
	writeJSON(w, 200, map[string]any{"code": 200, "message": "Token valid.", "valid": true, "user_name": u.Username})
}

func (s *Server) lbSubmit(w http.ResponseWriter, r *http.Request) {
	u := s.lbTokenUser(w, r)
	if u == nil {
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		lbErr(w, 400, "Cannot read request body.")
		return
	}
	var req struct {
		ListenType string      `json:"listen_type"`
		Payload    []lb.Listen `json:"payload"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		lbErr(w, 400, "Cannot parse JSON document: "+err.Error())
		return
	}
	switch req.ListenType {
	case "single", "import", "playing_now":
	default:
		lbErr(w, 400, "JSON document must contain a valid listen_type: single, import or playing_now.")
		return
	}
	if len(req.Payload) == 0 {
		lbErr(w, 400, "JSON document does not contain any listens.")
		return
	}
	if req.ListenType != "import" && len(req.Payload) != 1 {
		lbErr(w, 400, "JSON document should contain exactly one listen for this listen_type.")
		return
	}
	// The submitted track metadata, verbatim, for the relay.
	var raw struct {
		Payload []struct {
			TrackMetadata json.RawMessage `json:"track_metadata"`
		} `json:"payload"`
	}
	json.Unmarshal(body, &raw)
	if req.ListenType == "playing_now" {
		in := req.Payload[0].ToInput("listenbrainz-api")
		if err := s.st.SetNowPlaying(r.Context(), u.ID, in); err != nil {
			lbErr(w, 400, err.Error())
			return
		}
		s.enrichNowPlaying(r.Context(), u.ID)
		s.rel.NowPlaying(u.ID, raw.Payload[0].TrackMetadata)
		writeJSON(w, 200, map[string]any{"status": "ok"})
		return
	}
	ins := make([]store.ListenInput, 0, len(req.Payload))
	for _, l := range req.Payload {
		if l.ListenedAt == 0 {
			lbErr(w, 400, "JSON document must contain listened_at for listens of type "+req.ListenType+".")
			return
		}
		in := l.ToInput("listenbrainz-api")
		if err := in.Clean(); err != nil {
			lbErr(w, 400, "JSON document must contain artist_name and track_name.")
			return
		}
		ins = append(ins, in)
	}
	if _, err := s.st.AddListens(r.Context(), u.ID, ins); err != nil {
		serverError(w, err)
		return
	}
	if req.ListenType == "single" {
		s.st.SettleNowPlaying(r.Context(), u.ID, ins)
	}
	rl := make([]relay.Listen, len(ins))
	for i, in := range ins {
		rl[i] = relay.Listen{ListenedAt: in.ListenedAt, TrackMetadata: raw.Payload[i].TrackMetadata}
	}
	s.rel.Enqueue(r.Context(), u.ID, rl)
	s.enr.Wake()
	writeJSON(w, 200, map[string]any{"status": "ok"})
}

func (s *Server) lbDeleteListen(w http.ResponseWriter, r *http.Request) {
	u := s.lbTokenUser(w, r)
	if u == nil {
		return
	}
	var req struct {
		ListenedAt    lb.Timestamp `json:"listened_at"`
		RecordingMSID string       `json:"recording_msid"`
	}
	if err := decodeBody(r, &req); err != nil || req.ListenedAt == 0 || req.RecordingMSID == "" {
		lbErr(w, 400, "listened_at and recording_msid are required.")
		return
	}
	if _, err := s.st.DeleteListenByMSID(r.Context(), u.ID, int64(req.ListenedAt), req.RecordingMSID); err != nil {
		serverError(w, err)
		return
	}
	s.rel.Wake()
	writeJSON(w, 200, map[string]any{"status": "ok"})
}

func (s *Server) lbListens(w http.ResponseWriter, r *http.Request) {
	u := s.lbTargetUser(w, r)
	if u == nil {
		return
	}
	count := int(qInt(r, "count", 25))
	if count < 1 {
		count = 25
	}
	if count > 1000 {
		count = 1000
	}
	q := store.ListenQuery{UserID: u.ID, Limit: count}
	minTS, maxTS := qInt(r, "min_ts", 0), qInt(r, "max_ts", 0)
	if maxTS > 0 {
		q.Max = maxTS // exclusive
	}
	if minTS > 0 {
		q.Min = minTS + 1 // exclusive in ListenBrainz
		if maxTS == 0 {
			// ListenBrainz returns the listens right after min_ts
			q.Ascending = true
		}
	}
	ls, err := s.st.Listens(r.Context(), q)
	if err != nil {
		serverError(w, err)
		return
	}
	if q.Ascending {
		for i, j := 0, len(ls)-1; i < j; i, j = i+1, j-1 {
			ls[i], ls[j] = ls[j], ls[i]
		}
	}
	out := make([]lb.Listen, len(ls))
	for i, l := range ls {
		out[i] = lb.FromStore(l, u.Username)
	}
	var oldest, latest int64
	s.st.DB().QueryRowContext(r.Context(), `SELECT coalesce(min(listened_at),0), coalesce(max(listened_at),0) FROM listens WHERE user_id=?`, u.ID).Scan(&oldest, &latest)
	writeJSON(w, 200, map[string]any{"payload": map[string]any{
		"count": len(out), "user_id": u.Username, "listens": out,
		"latest_listen_ts": latest, "oldest_listen_ts": oldest,
	}})
}

func (s *Server) lbListenCount(w http.ResponseWriter, r *http.Request) {
	u := s.lbTargetUser(w, r)
	if u == nil {
		return
	}
	n, _ := s.st.ListenCount(r.Context(), u.ID)
	writeJSON(w, 200, map[string]any{"payload": map[string]any{"count": n}})
}

func (s *Server) lbPlayingNow(w http.ResponseWriter, r *http.Request) {
	u := s.lbTargetUser(w, r)
	if u == nil {
		return
	}
	np, err := s.st.NowPlaying(r.Context(), u.ID)
	if err != nil {
		serverError(w, err)
		return
	}
	listens := []map[string]any{}
	if np != nil {
		l := lb.FromStore(np.Listen, u.Username)
		listens = append(listens, map[string]any{"track_metadata": l.TrackMetadata, "playing_now": true, "user_name": u.Username})
	}
	writeJSON(w, 200, map[string]any{"payload": map[string]any{
		"count": len(listens), "user_id": u.Username, "playing_now": true, "listens": listens,
	}})
}

func (s *Server) lbFeedback(w http.ResponseWriter, r *http.Request) {
	u := s.lbTokenUser(w, r)
	if u == nil {
		return
	}
	var req struct {
		RecordingMBID string `json:"recording_mbid"`
		RecordingMSID string `json:"recording_msid"`
		Score         int    `json:"score"`
		// extension: allow loving by name
		ArtistName string `json:"artist_name"`
		TrackName  string `json:"track_name"`
	}
	if err := decodeBody(r, &req); err != nil {
		lbErr(w, 400, "Invalid JSON.")
		return
	}
	if req.Score < -1 || req.Score > 1 {
		lbErr(w, 400, "Score must be -1, 0 or 1.")
		return
	}
	id, err := s.st.TrackByRef(r.Context(), req.RecordingMBID, req.RecordingMSID)
	if err != nil && req.ArtistName != "" && req.TrackName != "" && req.Score == 1 {
		if _, err := s.st.LoveByName(r.Context(), u.ID, store.ListenInput{Artist: req.ArtistName, Track: req.TrackName, RecordingMBID: req.RecordingMBID}, time.Now().Unix()); err != nil {
			serverError(w, err)
			return
		}
		writeJSON(w, 200, map[string]any{"status": "ok"})
		return
	}
	if err != nil {
		lbErr(w, 404, "Recording not found in your listening history.")
		return
	}
	if err := s.st.SetLoved(r.Context(), u.ID, id, req.Score == 1, 0); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"status": "ok"})
}

func (s *Server) lbGetFeedback(w http.ResponseWriter, r *http.Request) {
	u := s.lbTargetUser(w, r)
	if u == nil {
		return
	}
	if sc := r.URL.Query().Get("score"); sc != "" && sc != "1" {
		writeJSON(w, 200, map[string]any{"feedback": []any{}, "count": 0, "total_count": 0, "offset": 0})
		return
	}
	count := int(qInt(r, "count", 100))
	if count < 1 || count > 1000 {
		count = 100
	}
	offset := int(qInt(r, "offset", 0))
	if offset < 0 {
		offset = 0
	}
	ts, total, err := s.st.Loved(r.Context(), u.ID, count, offset)
	if err != nil {
		serverError(w, err)
		return
	}
	withMeta := r.URL.Query().Get("metadata") == "true"
	fb := make([]lb.Feedback, len(ts))
	for i, t := range ts {
		f := lb.Feedback{Created: lb.Timestamp(*t.LovedAt), RecordingMSID: t.MSID, Score: 1, UserID: u.Username}
		if t.MBID != nil {
			f.RecordingMBID = *t.MBID
		}
		if withMeta {
			f.TrackMetadata = &lb.TrackMetadata{ArtistName: t.Artist, TrackName: t.Title, ReleaseName: t.Album}
		}
		fb[i] = f
	}
	writeJSON(w, 200, map[string]any{"feedback": fb, "count": len(fb), "total_count": total, "offset": offset})
}

// lbRange maps ListenBrainz stats ranges to our ranges.
func (s *Server) lbRange(userID int64, name string) (store.Range, error) {
	now := time.Now().In(s.st.UserLocation(userID))
	switch name {
	case "this_week":
		return s.st.ParseRange(userID, "week", "", "", "")
	case "this_month":
		return s.st.ParseRange(userID, "month", "", "", "")
	case "this_year":
		return s.st.ParseRange(userID, "year", "", "", "")
	case "week":
		return s.st.ParseRange(userID, "week", now.AddDate(0, 0, -7).Format("2006-01-02"), "", "")
	case "month":
		return s.st.ParseRange(userID, "month", now.AddDate(0, -1, 0).Format("2006-01-02"), "", "")
	case "year":
		return s.st.ParseRange(userID, "year", now.AddDate(-1, 0, 0).Format("2006-01-02"), "", "")
	case "quarter":
		return s.st.ParseRange(userID, "90d", "", "", "")
	case "half_yearly":
		return s.st.ParseRange(userID, "custom", "", now.AddDate(0, -6, 0).Format("2006-01-02"), now.Format("2006-01-02"))
	default:
		return s.st.ParseRange(userID, "all", "", "", "")
	}
}

func (s *Server) lbStats(w http.ResponseWriter, r *http.Request) {
	u := s.lbTargetUser(w, r)
	if u == nil {
		return
	}
	kinds := map[string]string{"artists": "artists", "releases": "albums", "recordings": "tracks", "release-groups": "albums"}
	kind, ok := kinds[r.PathValue("kind")]
	if !ok {
		lbErr(w, 404, "Unknown statistic.")
		return
	}
	rangeName := r.URL.Query().Get("range")
	if rangeName == "" {
		rangeName = "all_time"
	}
	rg, err := s.lbRange(u.ID, rangeName)
	if err != nil {
		lbErr(w, 400, err.Error())
		return
	}
	count := int(qInt(r, "count", 25))
	if count < 1 || count > 1000 {
		count = 25
	}
	offset := int(qInt(r, "offset", 0))
	if offset < 0 {
		offset = 0
	}
	tl, err := s.st.Top(r.Context(), u.ID, kind, rg, count, offset)
	if err != nil {
		serverError(w, err)
		return
	}
	items := make([]map[string]any, len(tl.Items))
	for i, it := range tl.Items {
		m := map[string]any{"listen_count": it.Plays}
		mb := ""
		if it.MBID != nil {
			mb = *it.MBID
		}
		switch kind {
		case "artists":
			m["artist_name"] = it.Name
			if mb != "" {
				m["artist_mbids"] = []string{mb}
			} else {
				m["artist_mbids"] = []string{}
			}
		case "albums":
			m["artist_name"] = it.Artist
			m["release_name"] = it.Name
			m["release_group_name"] = it.Name
			m["release_mbid"] = mb
		case "tracks":
			m["artist_name"] = it.Artist
			m["track_name"] = it.Name
			m["recording_mbid"] = mb
		}
		items[i] = m
	}
	key := r.PathValue("kind")
	if key == "release-groups" {
		key = "release_groups"
	}
	writeJSON(w, 200, map[string]any{"payload": map[string]any{
		key: items, "count": len(items), "offset": offset, "range": rangeName,
		"total_" + strings.TrimSuffix(key, "s") + "_count": tl.Total,
		"from_ts": rg.From, "to_ts": rg.To, "last_updated": time.Now().Unix(), "user_id": u.Username,
	}})
}

func (s *Server) lbLatestImport(w http.ResponseWriter, r *http.Request) {
	actor, _ := s.resolveActor(r)
	var u *store.User
	if name := strings.TrimSpace(r.URL.Query().Get("user_name")); name != "" {
		cand, err := s.st.UserByUsername(name)
		if err == nil && (cand.Public || (actor != nil && actor.ID == cand.ID)) {
			u = cand
		}
	} else if actor != nil {
		u = actor
	} else if s.st.UserCount() == 1 {
		if cand, err := s.st.DefaultUser(); err == nil && cand.Public {
			u = cand
		}
	}
	if u == nil {
		lbErr(w, 401, "You need to provide an Authorization header.")
		return
	}
	writeJSON(w, 200, map[string]any{"musicbrainz_id": u.Username, "latest_import": u.LatestImport})
}

func (s *Server) lbSetLatestImport(w http.ResponseWriter, r *http.Request) {
	u := s.lbTokenUser(w, r)
	if u == nil {
		return
	}
	var req struct {
		TS int64 `json:"ts"`
	}
	if err := decodeBody(r, &req); err != nil {
		lbErr(w, 400, "Invalid JSON.")
		return
	}
	if err := s.st.SetUserLatestImport(u.ID, req.TS); err != nil {
		serverError(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"status": "ok"})
}
