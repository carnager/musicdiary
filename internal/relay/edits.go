package relay

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/store"
)

const (
	// ListenBrainz shows submitted listens only after a while, so a copy that
	// is missing right after a submission is looked up again.
	settleTime = 3 * time.Minute
	// ListenBrainz deletes once an hour. A listen submitted again at the same
	// time before that would be ignored as a duplicate and then deleted.
	deleteTime = 70 * time.Minute
)

// flushEdits repeats queued edits on the target, in order. It reports whether
// there are listens to submit again.
func (r *Relay) flushEdits(ctx context.Context, userID int64) (resubmit bool) {
	ok, base, token := r.userConfig(userID)
	if !ok || r.st.RelayListensPending(ctx, userID) {
		return false
	}
	items, err := r.st.RelayEdits(ctx, userID)
	if err != nil || len(items) == 0 {
		return false
	}
	now := time.Now().Unix()
	remote := &remoteListens{r: r, base: base, token: token}
	// An edit has to wait for an earlier one of the same listen.
	waiting := map[string]bool{}
	for _, it := range items {
		if ctx.Err() != nil {
			return resubmit
		}
		var e store.RelayEdit
		if err := json.Unmarshal([]byte(it.Payload), &e); err != nil {
			log.Printf("relay: dropping unreadable edit: %v", err)
			r.st.RelayDone(ctx, []int64{it.ID})
			continue
		}
		from, to := listenKey(e.At, e.Artist, e.Track), newKey(e)
		if it.NextTry > now || waiting[from] || waiting[to] {
			waiting[from], waiting[to] = true, true
			continue
		}
		sent, err := r.applyEdit(ctx, userID, it, e, remote)
		if err == errNotYet {
			waiting[from], waiting[to] = true, true
			r.st.RelayRetry(ctx, []int64{it.ID}, time.Now().Add(time.Minute))
			continue
		}
		if err != nil {
			// The target is likely down for the others as well.
			r.fail(ctx, userID, []int64{it.ID}, it.Attempts, err)
			return resubmit
		}
		resubmit = resubmit || sent
		r.setStatus(userID, "", 0)
	}
	return resubmit
}

var errNotYet = fmt.Errorf("listen has not arrived yet")

func (r *Relay) applyEdit(ctx context.Context, userID int64, it store.RelayItem, e store.RelayEdit, remote *remoteListens) (resubmit bool, err error) {
	if e.MSID == "" {
		found, err := remote.find(ctx, e.At, e.Artist, e.Track)
		if err != nil {
			return false, err
		}
		if found == nil {
			if it.Attempts < 3 && r.settling(userID) {
				return false, errNotYet
			}
			// Never relayed, or already gone.
			return false, r.st.RelayDone(ctx, []int64{it.ID})
		}
		e.MSID = found.MSID
		if e.NewAt > 0 {
			e.Listen = resubmission(found.TrackMetadata, e)
		}
		// Saved first, so an interruption cannot lose the listen between its
		// deletion and the new submission.
		if err := r.st.SaveRelayEdit(ctx, it.ID, e); err != nil {
			return false, err
		}
	}
	code, err := r.call(ctx, "POST", remote.base, "/1/delete-listen", remote.token, map[string]any{"listened_at": e.At, "recording_msid": e.MSID}, nil)
	if code == 400 {
		log.Printf("relay: dropping edit rejected by server: %v", err)
		return false, r.st.RelayDone(ctx, []int64{it.ID})
	}
	if err != nil {
		return false, err
	}
	prefix := strconv.FormatInt(userID, 10) + "\x00"
	r.mu.Lock()
	for k, at := range r.deleted {
		if time.Since(at) > deleteTime {
			delete(r.deleted, k)
		}
	}
	r.deleted[prefix+listenKey(e.At, e.Artist, e.Track)] = time.Now()
	gone, again := r.deleted[prefix+newKey(e)]
	r.mu.Unlock()
	if e.NewAt == 0 {
		return false, r.st.RelayDone(ctx, []int64{it.ID})
	}
	var after int64
	// Another album gives the listen a new id, so it does not collide.
	if again && !(e.Names != nil && e.NewAt == e.At) {
		after = gone.Add(deleteTime).Unix()
	}
	return after == 0, r.st.RelayResubmit(ctx, it.ID, e.Listen, after)
}

// settling reports whether listens sent recently may not be visible yet.
func (r *Relay) settling(userID int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.started) < settleTime {
		return true
	}
	st := r.status[userID]
	return st != nil && time.Since(time.Unix(st.lastSent, 0)) < settleTime
}

func listenKey(at int64, artist, track string) string {
	return strconv.FormatInt(at, 10) + "\x00" + store.Key(artist) + "\x00" + store.Key(track)
}

func newKey(e store.RelayEdit) string {
	if e.NewAt == 0 {
		return listenKey(e.At, e.Artist, e.Track)
	}
	if e.Names != nil {
		return listenKey(e.NewAt, e.Names.Artist, e.Names.Track)
	}
	return listenKey(e.NewAt, e.Artist, e.Track)
}

// resubmission is the target's own copy with the edited time and names.
func resubmission(meta map[string]any, e store.RelayEdit) json.RawMessage {
	delete(meta, "mbid_mapping") // added by ListenBrainz
	info, _ := meta["additional_info"].(map[string]any)
	delete(info, "recording_msid")
	if n := e.Names; n != nil {
		renamed := store.Key(n.Artist) != store.Key(e.Artist) || store.Key(n.Track) != store.Key(e.Track)
		meta["artist_name"], meta["track_name"], meta["release_name"] = n.Artist, n.Track, n.Album
		if n.Album == "" {
			delete(meta, "release_name")
		}
		// Ids that belong to the old names.
		for _, k := range []string{"release_mbid", "release_group_mbid", "release_artist_name", "release_artist_names", "tracknumber", "discnumber"} {
			delete(info, k)
		}
		if renamed {
			for _, k := range []string{"recording_mbid", "track_mbid", "work_mbids", "artist_mbids", "artist_names", "isrc", "spotify_id", "origin_url", "spotify_artist_ids", "spotify_album_id", "spotify_album_artist_ids"} {
				delete(info, k)
			}
		}
	}
	return mustJSON(Listen{ListenedAt: e.NewAt, TrackMetadata: mustJSON(meta)})
}

type remoteListen struct {
	ListenedAt    int64          `json:"listened_at"`
	MSID          string         `json:"recording_msid"`
	TrackMetadata map[string]any `json:"track_metadata"`
}

// remoteListens looks up listens on the target. It keeps the last page, as
// edits often concern listens next to each other.
type remoteListens struct {
	r           *Relay
	base, token string
	user        string
	page        []remoteListen
	from, to    int64 // the page has every listen after from and before to
}

const pageSize = 100

func (l *remoteListens) find(ctx context.Context, at int64, artist, track string) (*remoteListen, error) {
	if at <= l.from || at >= l.to {
		if err := l.load(ctx, at+1); err != nil {
			return nil, err
		}
	}
	for i, x := range l.page {
		a, _ := x.TrackMetadata["artist_name"].(string)
		t, _ := x.TrackMetadata["track_name"].(string)
		if x.ListenedAt == at && x.MSID != "" && store.Key(a) == store.Key(artist) && store.Key(t) == store.Key(track) {
			return &l.page[i], nil
		}
	}
	return nil, nil
}

func (l *remoteListens) load(ctx context.Context, before int64) error {
	if l.user == "" {
		name, err := l.r.Validate(ctx, l.base, l.token)
		if err != nil {
			return err
		}
		if name == "" {
			return fmt.Errorf("%s did not tell the user name for the token", l.base)
		}
		l.user = name
	}
	var res struct {
		Payload struct {
			Listens []remoteListen `json:"listens"`
		} `json:"payload"`
	}
	path := fmt.Sprintf("/1/user/%s/listens?max_ts=%d&count=%d", url.PathEscape(l.user), before, pageSize)
	if _, err := l.r.call(ctx, "GET", l.base, path, l.token, nil, &res); err != nil {
		return err
	}
	l.page, l.from, l.to = res.Payload.Listens, 0, before
	if n := len(l.page); n > 0 {
		l.from = l.page[n-1].ListenedAt
	}
	return nil
}

// waitForQuota pauses when the target's rate limit is used up.
func waitForQuota(ctx context.Context, h http.Header) {
	left, err := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Remaining")))
	if err != nil || left > 0 {
		return
	}
	secs, _ := strconv.Atoi(strings.TrimSpace(h.Get("X-RateLimit-Reset-In")))
	select {
	case <-ctx.Done():
	case <-time.After(time.Duration(min(max(secs, 1), 60)) * time.Second):
	}
}
