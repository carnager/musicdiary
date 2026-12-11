package enrich

import (
	"context"
	"regexp"
	"sort"
	"strings"

	"musicdiary/internal/store"
)

// ---- MusicBrainz -----------------------------------------------------------

type mbTag struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

type mbArtist struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	Score          int    `json:"score"`
	Type           string `json:"type"`
	Country        string `json:"country"`
	Disambiguation string `json:"disambiguation"`
	Area           *struct {
		Name string `json:"name"`
	} `json:"area"`
	BeginArea *struct {
		Name string `json:"name"`
	} `json:"begin-area"`
	LifeSpan struct {
		Begin string `json:"begin"`
		End   string `json:"end"`
		Ended bool   `json:"ended"`
	} `json:"life-span"`
	Tags      []mbTag `json:"tags"`
	Genres    []mbTag `json:"genres"`
	Relations []struct {
		Type string `json:"type"`
		URL  struct {
			Resource string `json:"resource"`
		} `json:"url"`
	} `json:"relations"`
	Aliases []struct {
		Name string `json:"name"`
	} `json:"aliases"`
}

func (c *client) mbSearchArtist(ctx context.Context, name string) (string, error) {
	var res struct {
		Artists []mbArtist `json:"artists"`
	}
	u := "https://musicbrainz.org/ws/2/artist?fmt=json&limit=10&query=" + q("artist:"+luceneQuote(name)+" OR alias:"+luceneQuote(name))
	if err := c.getJSON(ctx, c.mb, u, &res); err != nil {
		return "", err
	}
	key := store.Key(name)
	for _, a := range res.Artists {
		if a.Score >= 90 && store.Key(a.Name) == key {
			return a.ID, nil
		}
	}
	for _, a := range res.Artists {
		if a.Score < 90 {
			continue
		}
		for _, al := range a.Aliases {
			if store.Key(al.Name) == key {
				return a.ID, nil
			}
		}
	}
	return "", errNotFound
}

func (c *client) mbArtist(ctx context.Context, mbid string) (*mbArtist, error) {
	var a mbArtist
	err := c.getJSON(ctx, c.mb, "https://musicbrainz.org/ws/2/artist/"+mbid+"?fmt=json&inc=tags+genres+url-rels", &a)
	return &a, err
}

func topTags(tags []mbTag, n int) []string {
	sort.SliceStable(tags, func(i, j int) bool { return tags[i].Count > tags[j].Count })
	var out []string
	for _, t := range tags {
		if t.Count <= 0 && len(out) > 0 {
			break
		}
		out = append(out, t.Name)
		if len(out) == n {
			break
		}
	}
	return out
}

type mbReleaseGroup struct {
	ID               string   `json:"id"`
	Title            string   `json:"title"`
	Score            int      `json:"score"`
	PrimaryType      string   `json:"primary-type"`
	SecondaryTypes   []string `json:"secondary-types"`
	FirstReleaseDate string   `json:"first-release-date"`
	ArtistCredit     []struct {
		Name   string `json:"name"`
		Artist struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"artist"`
	} `json:"artist-credit"`
	Releases []struct {
		ID string `json:"id"`
	} `json:"releases"`
	Tags   []mbTag `json:"tags"`
	Genres []mbTag `json:"genres"`
}

func (c *client) mbSearchReleaseGroup(ctx context.Context, artist, artistMBID, title string) (*mbReleaseGroup, error) {
	try := func(t string) (*mbReleaseGroup, error) {
		aq := "artist:" + luceneQuote(artist)
		if artistMBID != "" {
			aq = "arid:" + artistMBID
		}
		var res struct {
			ReleaseGroups []mbReleaseGroup `json:"release-groups"`
		}
		u := "https://musicbrainz.org/ws/2/release-group?fmt=json&limit=10&query=" + q("releasegroup:"+luceneQuote(t)+" AND "+aq)
		if err := c.getJSON(ctx, c.mb, u, &res); err != nil {
			return nil, err
		}
		key := store.Key(t)
		var best *mbReleaseGroup
		for i := range res.ReleaseGroups {
			rg := &res.ReleaseGroups[i]
			if rg.Score < 85 || store.Key(rg.Title) != key {
				continue
			}
			if best == nil || (best.PrimaryType != "Album" && rg.PrimaryType == "Album") {
				best = rg
			}
		}
		if best == nil {
			return nil, errNotFound
		}
		return best, nil
	}
	rg, err := try(title)
	if err == errNotFound {
		if s := store.StripEdition(title); s != title {
			rg, err = try(s)
		}
	}
	return rg, err
}

func (c *client) mbReleaseGroupOfRelease(ctx context.Context, releaseMBID string) (*mbReleaseGroup, error) {
	var res struct {
		ReleaseGroup mbReleaseGroup `json:"release-group"`
		Tags         []mbTag        `json:"tags"`
		Genres       []mbTag        `json:"genres"`
	}
	if err := c.getJSON(ctx, c.mb, "https://musicbrainz.org/ws/2/release/"+releaseMBID+"?fmt=json&inc=release-groups+genres+tags", &res); err != nil {
		return nil, err
	}
	rg := &res.ReleaseGroup
	if len(rg.Genres) == 0 {
		rg.Genres = res.Genres
	}
	if len(rg.Tags) == 0 {
		rg.Tags = res.Tags
	}
	return rg, nil
}

func (c *client) mbReleaseGroup(ctx context.Context, rgid string) (*mbReleaseGroup, error) {
	var rg mbReleaseGroup
	err := c.getJSON(ctx, c.mb, "https://musicbrainz.org/ws/2/release-group/"+rgid+"?fmt=json&inc=tags+genres+artist-credits", &rg)
	return &rg, err
}

// ---- Deezer ----------------------------------------------------------------

type dzArtist struct {
	ID         int64  `json:"id"`
	Name       string `json:"name"`
	Link       string `json:"link"`
	PictureXL  string `json:"picture_xl"`
	MD5Image   string `json:"md5_image"`
	NbFan      int64  `json:"nb_fan"`
	NbAlbum    int64  `json:"nb_album"`
	PictureBig string `json:"picture_big"`
}

func (c *client) deezerArtist(ctx context.Context, name string) (*dzArtist, error) {
	var res struct {
		Data []dzArtist `json:"data"`
	}
	if err := c.getJSON(ctx, c.deezer, "https://api.deezer.com/search/artist?limit=10&q="+q(name), &res); err != nil {
		return nil, err
	}
	key := store.Key(name)
	var best *dzArtist
	for i := range res.Data {
		a := &res.Data[i]
		if store.Key(a.Name) == key && (best == nil || a.NbFan > best.NbFan) {
			best = a
		}
	}
	if best == nil {
		return nil, errNotFound
	}
	return best, nil
}

type dzAlbum struct {
	ID         int64  `json:"id"`
	Title      string `json:"title"`
	Link       string `json:"link"`
	CoverXL    string `json:"cover_xl"`
	MD5Image   string `json:"md5_image"`
	RecordType string `json:"record_type"`
	Artist     struct {
		Name string `json:"name"`
	} `json:"artist"`
}

func (c *client) deezerAlbum(ctx context.Context, artist, title string) (*dzAlbum, error) {
	find := func(t string) (*dzAlbum, error) {
		var res struct {
			Data []dzAlbum `json:"data"`
		}
		qs := `artist:"` + artist + `" album:"` + t + `"`
		if err := c.getJSON(ctx, c.deezer, "https://api.deezer.com/search/album?limit=10&q="+q(qs), &res); err != nil {
			return nil, err
		}
		ak, tk := store.Key(artist), store.Key(t)
		for i := range res.Data {
			a := &res.Data[i]
			if store.Key(a.Artist.Name) == ak && (store.Key(a.Title) == tk || store.Key(store.StripEdition(a.Title)) == tk) && a.CoverXL != "" && !strings.Contains(a.CoverXL, "/cover//") {
				return a, nil
			}
		}
		return nil, errNotFound
	}
	a, err := find(title)
	if err == errNotFound {
		if s := store.StripEdition(title); s != title {
			a, err = find(s)
		}
	}
	return a, err
}

// ---- fanart.tv -------------------------------------------------------------

type faImage struct {
	URL   string `json:"url"`
	Likes string `json:"likes"`
}

type faArtist struct {
	Thumbs      []faImage `json:"artistthumb"`
	Backgrounds []faImage `json:"artistbackground"`
	Logos       []faImage `json:"hdmusiclogo"`
	Albums      map[string]struct {
		Covers []faImage `json:"albumcover"`
	} `json:"albums"`
}

func (c *client) fanartArtist(ctx context.Context, key, mbid string) (*faArtist, error) {
	var res faArtist
	err := c.getJSON(ctx, c.fanart, "https://webservice.fanart.tv/v3/music/"+mbid+"?api_key="+q(key), &res)
	return &res, err
}

func bestImage(imgs []faImage) string {
	best, likes := "", -1
	for _, i := range imgs {
		n := 0
		for _, ch := range i.Likes {
			n = n*10 + int(ch-'0')
		}
		if n > likes {
			best, likes = i.URL, n
		}
	}
	return best
}

// ---- Wikipedia (via Wikidata) ---------------------------------------------

type wikiSummary struct {
	Extract     string `json:"extract"`
	ContentURLs struct {
		Desktop struct {
			Page string `json:"page"`
		} `json:"desktop"`
	} `json:"content_urls"`
}

var (
	wikidataQIDRe = regexp.MustCompile(`^Q[0-9]+$`)
	wikiLangRe    = regexp.MustCompile(`^[a-z]{2,3}(-[a-z0-9]{2,8})?$`)
)

func (c *client) wikipediaBio(ctx context.Context, wikidataURL, lang string) (string, string, error) {
	qid := wikidataURL[strings.LastIndex(wikidataURL, "/")+1:]
	if !wikidataQIDRe.MatchString(qid) {
		return "", "", errNotFound
	}
	lang = strings.ToLower(strings.TrimSpace(lang))
	if !wikiLangRe.MatchString(lang) {
		lang = "en"
	}
	var wd struct {
		Entities map[string]struct {
			Sitelinks map[string]struct {
				Title string `json:"title"`
			} `json:"sitelinks"`
		} `json:"entities"`
	}
	if err := c.getJSON(ctx, c.wiki, "https://www.wikidata.org/wiki/Special:EntityData/"+qid+".json", &wd); err != nil {
		return "", "", err
	}
	ent, ok := wd.Entities[qid]
	if !ok {
		return "", "", errNotFound
	}
	site := lang + "wiki"
	sl, ok := ent.Sitelinks[site]
	if !ok {
		lang, site = "en", "enwiki"
		if sl, ok = ent.Sitelinks[site]; !ok {
			return "", "", errNotFound
		}
	}
	var sum wikiSummary
	title := strings.ReplaceAll(sl.Title, " ", "_")
	if err := c.getJSON(ctx, c.wiki, "https://"+lang+".wikipedia.org/api/rest_v1/page/summary/"+q(title), &sum); err != nil {
		return "", "", err
	}
	return sum.Extract, sum.ContentURLs.Desktop.Page, nil
}
