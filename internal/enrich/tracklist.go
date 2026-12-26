package enrich

import (
	"context"
	"encoding/json"
	"strings"

	"musicdiary/internal/store"
)

// AlbumTrack is one entry of an album's track list.
type AlbumTrack struct {
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	MBID       string `json:"recording_mbid,omitempty"`
}

type mbRelease struct {
	Status string `json:"status"`
	Date   string `json:"date"`
	Media  []struct {
		Format string `json:"format"`
		Tracks []struct {
			Title        string `json:"title"`
			Length       int64  `json:"length"`
			ArtistCredit []struct {
				Name       string `json:"name"`
				JoinPhrase string `json:"joinphrase"`
			} `json:"artist-credit"`
			Recording struct {
				ID     string `json:"id"`
				Length int64  `json:"length"`
				Video  bool   `json:"video"`
			} `json:"recording"`
		} `json:"tracks"`
	} `json:"media"`
}

func (r *mbRelease) tracks() []AlbumTrack {
	var out []AlbumTrack
	for _, m := range r.Media {
		if strings.Contains(m.Format, "DVD") || strings.Contains(m.Format, "Blu-ray") {
			continue
		}
		for _, t := range m.Tracks {
			if t.Recording.Video {
				continue
			}
			x := AlbumTrack{Title: t.Title, DurationMs: t.Length, MBID: t.Recording.ID}
			if x.DurationMs == 0 {
				x.DurationMs = t.Recording.Length
			}
			for _, c := range t.ArtistCredit {
				x.Artist += c.Name + c.JoinPhrase
			}
			out = append(out, x)
		}
	}
	return out
}

// Tracklist looks up an album on MusicBrainz. Tracks that are in the diary get
// the names they have there. It returns nothing for an album without a match,
// or when fetching metadata is switched off.
func (e *Enricher) Tracklist(ctx context.Context, a *store.Album, known []store.Track) ([]AlbumTrack, error) {
	if !e.enabled() {
		return nil, nil
	}
	const inc = "?fmt=json&inc=recordings+artist-credits"
	var releases []mbRelease
	if a.MBID != nil && store.IsValidMBID(*a.MBID) {
		var r mbRelease
		err := e.c.getJSON(ctx, e.c.mb, "https://musicbrainz.org/ws/2/release/"+*a.MBID+inc, &r)
		if soft(err) != nil {
			return nil, err
		}
		if err == nil {
			releases = append(releases, r)
		}
	}
	if len(releases) == 0 {
		group := ""
		if a.RGMBID != nil {
			group = *a.RGMBID
		}
		var info struct {
			Group string `json:"release_group_mbid"`
		}
		if !store.IsValidMBID(group) && json.Unmarshal(a.Info, &info) == nil {
			group = info.Group
		}
		if !store.IsValidMBID(group) {
			return nil, nil
		}
		var res struct {
			Releases []mbRelease `json:"releases"`
		}
		err := e.c.getJSON(ctx, e.c.mb, "https://musicbrainz.org/ws/2/release"+inc+"&limit=25&release-group="+group, &res)
		if soft(err) != nil {
			return nil, err
		}
		releases = res.Releases
	}
	byTitle := make(map[string]*store.Track, len(known))
	for i := range known {
		byTitle[store.Key(known[i].Title)] = &known[i]
	}
	return pickRelease(releases, byTitle), nil
}

// pickRelease chooses the edition that has most of the known tracks and among
// those the shortest one, as deluxe editions have the standard one's tracks too.
func pickRelease(releases []mbRelease, known map[string]*store.Track) []AlbumTrack {
	var best []AlbumTrack
	bestHits, bestOfficial, bestDate := -1, false, ""
	for i := range releases {
		r := &releases[i]
		tracks := r.tracks()
		if len(tracks) == 0 {
			continue
		}
		seen := map[string]bool{}
		for _, t := range tracks {
			if k := store.Key(t.Title); known[k] != nil {
				seen[k] = true
			}
		}
		hits, official, date := len(seen), r.Status == "Official", r.Date
		if date == "" {
			date = "9999"
		}
		better := false
		switch {
		case hits != bestHits:
			better = hits > bestHits
		case official != bestOfficial:
			better = official
		case len(tracks) != len(best):
			better = len(tracks) < len(best)
		default:
			better = date < bestDate
		}
		if better {
			best, bestHits, bestOfficial, bestDate = tracks, hits, official, date
		}
	}
	for i := range best {
		if t := known[store.Key(best[i].Title)]; t != nil {
			best[i].Title, best[i].Artist = t.Title, t.Artist
		}
	}
	return best
}
