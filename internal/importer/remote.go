package importer

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/lb"
	"musicdiary/internal/ratelimit"
	"musicdiary/internal/store"
)

// ---- Last.fm ---------------------------------------------------------------

type lfmText struct {
	Text string `json:"#text"`
	MBID string `json:"mbid"`
	Name string `json:"name"`
}

type lfmTrack struct {
	Name   string  `json:"name"`
	MBID   string  `json:"mbid"`
	Artist lfmText `json:"artist"`
	Album  lfmText `json:"album"`
	Date   *struct {
		UTS string `json:"uts"`
	} `json:"date"`
	Attr *struct {
		NowPlaying string `json:"nowplaying"`
	} `json:"@attr"`
}

type lfmAttr struct {
	Page       string `json:"page"`
	TotalPages string `json:"totalPages"`
	Total      string `json:"total"`
}

// tracks may be an array or (for single results) an object.
func decodeTracks(raw json.RawMessage) []lfmTrack {
	var arr []lfmTrack
	if json.Unmarshal(raw, &arr) == nil {
		return arr
	}
	var one lfmTrack
	if json.Unmarshal(raw, &one) == nil && one.Name != "" {
		return []lfmTrack{one}
	}
	return nil
}

type LastFMParams struct {
	User    string `json:"user"`
	Since   int64  `json:"since,omitempty"`
	Listens bool   `json:"listens"`
	Loved   bool   `json:"loved"`
}

func (m *Manager) StartLastFM(userID int64, p LastFMParams) (int64, error) {
	key := m.st.Setting("lastfm_key")
	if key == "" {
		return 0, errors.New("a Last.fm API key is required (Settings)")
	}
	if p.User == "" {
		return 0, errors.New("user is required")
	}
	return m.start(userID, "lastfm", p, func(j *job) error {
		base := "https://ws.audioscrobbler.com/2.0/?format=json&api_key=" + url.QueryEscape(key) + "&user=" + url.QueryEscape(p.User)
		if p.Listens {
			to := time.Now().Unix()
			for page, total := 1, 1; page <= total; page++ {
				u := fmt.Sprintf("%s&method=user.getrecenttracks&limit=200&page=%d&to=%d", base, page, to)
				if p.Since > 0 {
					u += fmt.Sprintf("&from=%d", p.Since+1)
				}
				var res struct {
					RecentTracks struct {
						Track json.RawMessage `json:"track"`
						Attr  lfmAttr         `json:"@attr"`
					} `json:"recenttracks"`
				}
				if err := m.getJSON(j.ctx, u, nil, &res); err != nil {
					return fmt.Errorf("last.fm page %d: %w", page, err)
				}
				total, _ = strconv.Atoi(res.RecentTracks.Attr.TotalPages)
				for _, t := range decodeTracks(res.RecentTracks.Track) {
					if t.Attr != nil && t.Attr.NowPlaying == "true" || t.Date == nil {
						continue
					}
					ts, _ := strconv.ParseInt(t.Date.UTS, 10, 64)
					j.add(store.ListenInput{
						ListenedAt: ts, Artist: t.Artist.Text, Track: t.Name, Album: t.Album.Text,
						ArtistMBID: t.Artist.MBID, ReleaseMBID: t.Album.MBID, RecordingMBID: t.MBID,
						Source: "lastfm", Client: "last.fm import",
					})
				}
				if err := j.flush(); err != nil {
					return err
				}
				j.progress(fmt.Sprintf("listens: page %d of %d", page, total))
			}
		}
		if p.Loved {
			for page, total := 1, 1; page <= total; page++ {
				var res struct {
					LovedTracks struct {
						Track json.RawMessage `json:"track"`
						Attr  lfmAttr         `json:"@attr"`
					} `json:"lovedtracks"`
				}
				u := fmt.Sprintf("%s&method=user.getlovedtracks&limit=1000&page=%d", base, page)
				if err := m.getJSON(j.ctx, u, nil, &res); err != nil {
					return fmt.Errorf("last.fm loved page %d: %w", page, err)
				}
				total, _ = strconv.Atoi(res.LovedTracks.Attr.TotalPages)
				for _, t := range decodeTracks(res.LovedTracks.Track) {
					var ts int64
					if t.Date != nil {
						ts, _ = strconv.ParseInt(t.Date.UTS, 10, 64)
					}
					j.love(store.ListenInput{Artist: t.Artist.Name, Track: t.Name, ArtistMBID: t.Artist.MBID, RecordingMBID: t.MBID}, ts)
				}
				j.progress(fmt.Sprintf("loved tracks: page %d of %d", page, total))
			}
		}
		return nil
	})
}

// ---- ListenBrainz ----------------------------------------------------------

type ListenBrainzParams struct {
	User    string `json:"user"`
	Token   string `json:"-"`
	BaseURL string `json:"base_url,omitempty"`
	Since   int64  `json:"since,omitempty"`
	Listens bool   `json:"listens"`
	Loved   bool   `json:"loved"`
}

func (m *Manager) StartListenBrainz(userID int64, p ListenBrainzParams) (int64, error) {
	if p.User == "" {
		return 0, errors.New("user is required")
	}
	if p.BaseURL == "" {
		p.BaseURL = "https://api.listenbrainz.org"
	}
	p.BaseURL = strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if pu, err := url.Parse(p.BaseURL); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return 0, errors.New("base_url must be a valid http:// or https:// URL")
	}
	hdr := http.Header{}
	if p.Token != "" {
		hdr.Set("Authorization", "Token "+p.Token)
	}
	return m.start(userID, "listenbrainz", p, func(j *job) error {
		userURL := p.BaseURL + "/1/user/" + url.PathEscape(p.User)
		if p.Listens {
			var total int64
			var cnt struct {
				Payload struct {
					Count int64 `json:"count"`
				} `json:"payload"`
			}
			if m.getJSON(j.ctx, userURL+"/listen-count", hdr, &cnt) == nil {
				total = cnt.Payload.Count
			}
			maxTS := time.Now().Unix() + 1
			seen := int64(0)
			for {
				u := fmt.Sprintf("%s/listens?count=1000&max_ts=%d", userURL, maxTS)
				if p.Since > 0 {
					u += fmt.Sprintf("&min_ts=%d", p.Since)
				}
				var res struct {
					Payload struct {
						Listens []lb.Listen `json:"listens"`
					} `json:"payload"`
				}
				if err := m.getJSON(j.ctx, u, hdr, &res); err != nil {
					return fmt.Errorf("listenbrainz: %w", err)
				}
				ls := res.Payload.Listens
				if len(ls) == 0 {
					break
				}
				oldest := maxTS
				for i := range ls {
					j.add(ls[i].ToInput("listenbrainz"))
					if ts := int64(ls[i].ListenedAt); ts < oldest {
						oldest = ts
					}
				}
				seen += int64(len(ls))
				if err := j.flush(); err != nil {
					return err
				}
				if total > 0 {
					j.progress(fmt.Sprintf("listens: %d of %d fetched", seen, total))
				} else {
					j.progress(fmt.Sprintf("listens: %d fetched, back to %s", seen, time.Unix(oldest, 0).Format("2006-01-02")))
				}
				if oldest >= maxTS {
					oldest = maxTS - 1
				}
				if oldest <= 0 || (p.Since > 0 && oldest <= p.Since) {
					break
				}
				maxTS = oldest
			}
		}
		if p.Loved {
			for offset := 0; ; {
				var res struct {
					Feedback   []lb.Feedback `json:"feedback"`
					TotalCount int           `json:"total_count"`
				}
				u := fmt.Sprintf("%s/1/feedback/user/%s/get-feedback?score=1&count=1000&offset=%d&metadata=true", p.BaseURL, url.PathEscape(p.User), offset)
				if err := m.getJSON(j.ctx, u, hdr, &res); err != nil {
					return fmt.Errorf("listenbrainz feedback: %w", err)
				}
				if len(res.Feedback) == 0 {
					break
				}
				for _, f := range res.Feedback {
					j.loveFeedback(f)
				}
				offset += len(res.Feedback)
				j.progress(fmt.Sprintf("loved tracks: %d of %d", offset, res.TotalCount))
				if offset >= res.TotalCount {
					break
				}
			}
			return j.resolvePendingLoves()
		}
		return nil
	})
}

func (j *job) loveFeedback(f lb.Feedback) {
	if f.Score != 1 {
		return
	}
	if tm := f.TrackMetadata; tm != nil && tm.ArtistName != "" && tm.TrackName != "" {
		in := store.ListenInput{Artist: tm.ArtistName, Track: tm.TrackName, RecordingMBID: f.RecordingMBID}
		j.love(in, int64(f.Created))
		return
	}
	if id, err := j.m.st.TrackByRef(j.ctx, f.RecordingMBID, f.RecordingMSID); err == nil {
		j.m.st.SetLoved(j.ctx, j.userID, id, true, int64(f.Created))
		j.loved++
	} else if f.RecordingMBID != "" {
		// Loved but never listened to (or listened under another id):
		// resolve the name via MusicBrainz after the import.
		j.pendingLoves = append(j.pendingLoves, f)
	} else {
		j.unresolvedLoves++
	}
}

// resolvePendingLoves looks up recordings on MusicBrainz (1 req/s) and loves
// them by artist and title, matching existing tracks where possible.
func (j *job) resolvePendingLoves() error {
	for i, f := range j.pendingLoves {
		if j.ctx.Err() != nil {
			return j.ctx.Err()
		}
		if !store.IsValidMBID(f.RecordingMBID) {
			j.unresolvedLoves++
			continue
		}
		j.progress(fmt.Sprintf("resolving loved tracks on MusicBrainz: %d of %d", i+1, len(j.pendingLoves)))
		if err := ratelimit.MusicBrainz.Wait(j.ctx); err != nil {
			return err
		}
		var rec struct {
			Title        string `json:"title"`
			Length       int64  `json:"length"`
			ArtistCredit []struct {
				Name       string `json:"name"`
				JoinPhrase string `json:"joinphrase"`
			} `json:"artist-credit"`
			Releases []struct {
				Title string `json:"title"`
			} `json:"releases"`
		}
		u := "https://musicbrainz.org/ws/2/recording/" + url.PathEscape(f.RecordingMBID) + "?fmt=json&inc=artist-credits+releases"
		if err := j.m.getJSON(j.ctx, u, http.Header{"User-Agent": {"musicdiary/1.0 ( self-hosted scrobble diary )"}}, &rec); err != nil {
			j.unresolvedLoves++
			continue
		}
		var artist strings.Builder
		for _, ac := range rec.ArtistCredit {
			artist.WriteString(ac.Name + ac.JoinPhrase)
		}
		in := store.ListenInput{Artist: artist.String(), Track: rec.Title, RecordingMBID: f.RecordingMBID, DurationMs: rec.Length}
		if ok, err := j.m.st.LoveByName(j.ctx, j.userID, in, int64(f.Created)); err == nil && ok {
			j.loved++
		} else if err != nil {
			j.unresolvedLoves++
		}
	}
	j.pendingLoves = nil
	return nil
}
