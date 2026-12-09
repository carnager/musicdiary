package store

import (
	"context"
	"regexp"
	"strings"
)

// Credit is one artist of a (possibly multi-artist) credit such as
// "Janelle Monáe feat. Big Boi". Join is the text following the name.
type Credit struct {
	Name string `json:"name"`
	MBID string `json:"mbid,omitempty"`
	Join string `json:"join,omitempty"`
}

// ArtistRef is a credited artist as returned by the API.
type ArtistRef struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Join string `json:"join,omitempty"`
}

var (
	// "A feat. B", "A ft B", "A featuring B", "A (feat. B)", "A w/ B"
	featRe = regexp.MustCompile(`(?i)\s*[(\[]?\s*\b(?:feat\.?|ft\.|ft|featuring)\s+|\s+w/\s*`)
	// separators inside a list of featured artists
	listRe = regexp.MustCompile(`\s*,\s*|\s+&\s+|\s+and\s+|\s+x\s+`)
	// "(feat. X)" / "[ft. X]" inside track titles
	titleFeatRe = regexp.MustCompile(`(?i)[(\[]\s*(?:feat\.?|ft\.?|featuring|with)\s+([^)\]]+)[)\]]|\s-\s*(?:feat\.?|ft\.?|featuring)\s+(.+)$`)
)

// splitList splits "B, C & D" into credits, keeping the separators.
func splitList(s string, known func(string) bool) []Credit {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	if known != nil && known(s) {
		return []Credit{{Name: s}}
	}
	var out []Credit
	locs := listRe.FindAllStringIndex(s, -1)
	prev := 0
	for _, l := range locs {
		name := strings.TrimSpace(s[prev:l[0]])
		if name == "" {
			// leading/double separator: give up splitting
			return []Credit{{Name: s}}
		}
		out = append(out, Credit{Name: name, Join: s[l[0]:l[1]]})
		prev = l[1]
	}
	last := strings.TrimSpace(s[prev:])
	if last == "" {
		return []Credit{{Name: s}}
	}
	return append(out, Credit{Name: last})
}

// SplitCredit splits an artist credit string. Only featuring-style
// credits are split; "Simon & Garfunkel" stays one artist. known reports
// whether a name is already a known artist (to keep "Earth, Wind & Fire").
func SplitCredit(s string, known func(string) bool) []Credit {
	s = strings.TrimSpace(s)
	loc := featRe.FindStringIndex(s)
	if loc == nil || loc[0] == 0 {
		return []Credit{{Name: s}}
	}
	if known != nil && known(s) {
		return []Credit{{Name: s}}
	}
	main := strings.TrimSpace(s[:loc[0]])
	join := s[loc[0]:loc[1]]
	rest := strings.TrimSpace(s[loc[1]:])
	if strings.ContainsAny(join, "([") {
		rest = strings.TrimRight(rest, ")] ")
		join = " " + strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(join), "(["))
		join = strings.TrimRight(join, " ") + " "
	}
	feats := splitList(rest, known)
	if main == "" || len(feats) == 0 {
		return []Credit{{Name: s}}
	}
	return append([]Credit{{Name: main, Join: join}}, feats...)
}

// TitleFeatures extracts featured artists mentioned in a track title.
func TitleFeatures(title string, known func(string) bool) []Credit {
	var out []Credit
	for _, m := range titleFeatRe.FindAllStringSubmatch(title, -1) {
		g := m[1]
		if g == "" {
			g = m[2]
		}
		out = append(out, splitList(g, known)...)
	}
	return out
}

// credits returns the credited artists of a listen: exact credits when the
// client (or the ListenBrainz mapping) provided them, otherwise parsed.
// The second value is the number of credits that make up the visible
// credit string; further entries come from the track title.
func (r *Resolver) credits(in *ListenInput) ([]Credit, int) {
	var cs []Credit
	if len(in.Credits) > 1 && r.creditsMatch(in) {
		cs = append(cs, in.Credits...)
	} else {
		cs = SplitCredit(in.Artist, r.known)
		if len(cs) == 1 {
			cs[0].MBID = in.ArtistMBID
			if len(in.Credits) == 1 && in.Credits[0].MBID != "" {
				cs[0].MBID = in.Credits[0].MBID
			}
		} else if len(in.ArtistMBIDs) == len(cs) {
			for i := range cs {
				cs[i].MBID = in.ArtistMBIDs[i]
			}
		}
	}
	shown := len(cs)
	seen := map[string]bool{}
	for _, c := range cs {
		seen[Key(c.Name)] = true
	}
	for _, f := range TitleFeatures(in.Track, r.known) {
		if !seen[Key(f.Name)] {
			seen[Key(f.Name)] = true
			cs = append(cs, Credit{Name: f.Name})
		}
	}
	return cs, shown
}

// creditsMatch guards against wrong ListenBrainz mappings: exact credits
// are used only if they agree with the scrobbled artist string.
func (r *Resolver) creditsMatch(in *ListenInput) bool {
	var joined strings.Builder
	for _, c := range in.Credits {
		joined.WriteString(c.Name + c.Join)
	}
	ak := Key(in.Artist)
	first := in.Credits[0]
	switch {
	case Key(joined.String()) == ak:
		return true
	case strings.HasPrefix(ak, Key(first.Name)):
		return true
	case first.MBID != "" && len(in.ArtistMBIDs) > 0 && in.ArtistMBIDs[0] == first.MBID:
		return true
	}
	return false
}

func (r *Resolver) known(name string) bool {
	k := Key(name)
	if _, ok := r.artists[k]; ok {
		return true
	}
	var one int
	r.tx.QueryRow(`SELECT 1 FROM artists WHERE name_key=?`, k).Scan(&one)
	return one == 1
}

// attachCredits loads the visible credited artists for a set of tracks.
func (s *Store) creditsFor(ctx context.Context, trackIDs []int64) map[int64][]ArtistRef {
	out := map[int64][]ArtistRef{}
	if len(trackIDs) == 0 {
		return out
	}
	seen := map[int64]bool{}
	var b strings.Builder
	args := make([]any, 0, len(trackIDs))
	for _, id := range trackIDs {
		if seen[id] {
			continue
		}
		seen[id] = true
		if len(args) > 0 {
			b.WriteByte(',')
		}
		b.WriteByte('?')
		args = append(args, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT ta.track_id, a.id, a.name, ta.join_phrase FROM track_artists ta JOIN artists a ON a.id=ta.artist_id
		WHERE ta.shown=1 AND ta.track_id IN (`+b.String()+`) ORDER BY ta.track_id, ta.position`, args...)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var tid int64
		var a ArtistRef
		rows.Scan(&tid, &a.ID, &a.Name, &a.Join)
		out[tid] = append(out[tid], a)
	}
	return out
}
