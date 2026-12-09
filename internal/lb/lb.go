// Package lb contains ListenBrainz wire types and conversions.
package lb

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"musicdiary/internal/store"
)

type TrackMetadata struct {
	ArtistName     string         `json:"artist_name"`
	TrackName      string         `json:"track_name"`
	ReleaseName    string         `json:"release_name,omitempty"`
	AdditionalInfo map[string]any `json:"additional_info,omitempty"`
	MBIDMapping    *MBIDMapping   `json:"mbid_mapping,omitempty"`
}

type MBIDMapping struct {
	RecordingMBID string   `json:"recording_mbid,omitempty"`
	ReleaseMBID   string   `json:"release_mbid,omitempty"`
	ArtistMBIDs   []string `json:"artist_mbids,omitempty"`
	RecordingName string   `json:"recording_name,omitempty"`
	Artists       []struct {
		Name       string `json:"artist_credit_name"`
		JoinPhrase string `json:"join_phrase"`
		MBID       string `json:"artist_mbid"`
	} `json:"artists,omitempty"`
}

// Timestamp accepts unix seconds as number or string, or RFC 3339.
type Timestamp int64

func (t *Timestamp) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" {
		*t = 0
		return nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		*t = Timestamp(n)
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02 15:04:05"} {
		if tm, err := time.Parse(layout, s); err == nil {
			*t = Timestamp(tm.Unix())
			return nil
		}
	}
	return &json.UnsupportedValueError{Str: s}
}

type Listen struct {
	ListenedAt    Timestamp     `json:"listened_at,omitempty"`
	InsertedAt    Timestamp     `json:"inserted_at,omitempty"`
	RecordingMSID string        `json:"recording_msid,omitempty"`
	UserName      string        `json:"user_name,omitempty"`
	TrackMetadata TrackMetadata `json:"track_metadata"`
}

func str(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 {
			if s, ok := v[0].(string); ok {
				return s
			}
		}
	}
	return ""
}

// singleMBID returns the artist MBID only for single-artist credits; for
// "A feat. B" the first MBID would describe the wrong entity.
func singleMBID(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any:
		if len(x) == 1 {
			s, _ := x[0].(string)
			return s
		}
	}
	return ""
}

func num(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case float64:
		return int64(v)
	case string:
		n, _ := strconv.ParseInt(v, 10, 64)
		return n
	}
	return 0
}

// ToInput converts a ListenBrainz listen into a store input.
func (l *Listen) ToInput(source string) store.ListenInput {
	tm := l.TrackMetadata
	ai := tm.AdditionalInfo
	if ai == nil {
		ai = map[string]any{}
	}
	in := store.ListenInput{
		ListenedAt:       int64(l.ListenedAt),
		Artist:           tm.ArtistName,
		Track:            tm.TrackName,
		Album:            tm.ReleaseName,
		ArtistMBID:       singleMBID(ai["artist_mbids"]),
		MSID:             l.RecordingMSID,
		ReleaseMBID:      str(ai, "release_mbid"),
		ReleaseGroupMBID: str(ai, "release_group_mbid"),
		RecordingMBID:    str(ai, "recording_mbid"),
		Client:           str(ai, "submission_client"),
		Source:           source,
	}
	if in.ArtistMBID == "" {
		in.ArtistMBID = str(ai, "artist_mbid")
	}
	if in.Client == "" {
		in.Client = str(ai, "media_player")
	}
	if in.Client == "" {
		in.Client = str(ai, "music_service_name")
	}
	if d := num(ai, "duration_ms"); d > 0 {
		in.DurationMs = d
	} else if d := num(ai, "duration"); d > 0 {
		in.DurationMs = d * 1000
	}
	if mb, ok := ai["artist_mbids"].([]any); ok {
		for _, v := range mb {
			if x, ok := v.(string); ok {
				in.ArtistMBIDs = append(in.ArtistMBIDs, x)
			}
		}
	}
	// Exact credits: newer clients send artist_names, the ListenBrainz
	// mapping (in exports and listen fetches) carries the full credit.
	if names, ok := ai["artist_names"].([]any); ok && len(names) > 1 {
		for i, v := range names {
			n, _ := v.(string)
			c := store.Credit{Name: n}
			if i < len(in.ArtistMBIDs) && len(in.ArtistMBIDs) == len(names) {
				c.MBID = in.ArtistMBIDs[i]
			}
			if i < len(names)-1 {
				c.Join = ", "
			}
			in.Credits = append(in.Credits, c)
		}
	}
	if m := tm.MBIDMapping; m != nil && len(in.Credits) == 0 && len(m.Artists) > 0 {
		for _, a := range m.Artists {
			in.Credits = append(in.Credits, store.Credit{Name: a.Name, MBID: a.MBID, Join: a.JoinPhrase})
		}
	}
	if m := tm.MBIDMapping; m != nil {
		if in.RecordingMBID == "" {
			in.RecordingMBID = m.RecordingMBID
		} else if m.RecordingMBID != "" && m.RecordingMBID != in.RecordingMBID {
			in.Refs = append(in.Refs, m.RecordingMBID)
		}
		// m.ReleaseMBID is deliberately ignored: it is ListenBrainz' pick of
		// *a* release containing the recording (often a single or a
		// compilation), not the album that was played.
		if in.ArtistMBID == "" && len(m.ArtistMBIDs) == 1 {
			in.ArtistMBID = m.ArtistMBIDs[0]
		}
	}
	// keep a compact copy of interesting additional info
	keep := map[string]any{}
	for _, k := range []string{"origin_url", "spotify_id", "isrc", "tracknumber", "media_player", "music_service", "music_service_name", "submission_client_version"} {
		if v, ok := ai[k]; ok && v != "" && v != nil {
			keep[k] = v
		}
	}
	if len(keep) > 0 {
		in.Extra, _ = json.Marshal(keep)
	}
	return in
}

// FromStore converts a stored listen to the ListenBrainz representation.
func FromStore(l store.Listen, user string) Listen {
	ai := map[string]any{"recording_msid": l.MSID}
	if l.TrackMBID != nil {
		ai["recording_mbid"] = *l.TrackMBID
	}
	if l.ArtistMBID != nil {
		ai["artist_mbids"] = []string{*l.ArtistMBID}
	}
	if l.AlbumMBID != nil {
		ai["release_mbid"] = *l.AlbumMBID
	}
	if l.DurationMs != nil {
		ai["duration_ms"] = *l.DurationMs
	}
	if l.Client != "" {
		ai["submission_client"] = l.Client
	}
	out := Listen{
		ListenedAt:    Timestamp(l.ListenedAt),
		InsertedAt:    Timestamp(l.ListenedAt),
		RecordingMSID: l.MSID,
		UserName:      user,
		TrackMetadata: TrackMetadata{
			ArtistName:     l.Artist,
			TrackName:      l.Track,
			ReleaseName:    l.Album,
			AdditionalInfo: ai,
		},
	}
	if l.TrackMBID != nil || l.AlbumMBID != nil || l.ArtistMBID != nil {
		m := &MBIDMapping{RecordingName: l.Track}
		if l.TrackMBID != nil {
			m.RecordingMBID = *l.TrackMBID
		}
		if l.AlbumMBID != nil {
			m.ReleaseMBID = *l.AlbumMBID
		}
		if l.ArtistMBID != nil {
			m.ArtistMBIDs = []string{*l.ArtistMBID}
		}
		out.TrackMetadata.MBIDMapping = m
	}
	return out
}

// Feedback is a ListenBrainz recording feedback item.
type Feedback struct {
	Created       Timestamp      `json:"created"`
	RecordingMBID string         `json:"recording_mbid,omitempty"`
	RecordingMSID string         `json:"recording_msid,omitempty"`
	Score         int            `json:"score"`
	UserID        string         `json:"user_id,omitempty"`
	TrackMetadata *TrackMetadata `json:"track_metadata,omitempty"`
}
