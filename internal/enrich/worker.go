package enrich

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"musicdiary/internal/store"
)

// Enricher runs in the background and fills in metadata and artwork. Items
// requested by the web UI jump the queue; otherwise the most played
// entities are processed first.
type Enricher struct {
	st       *store.Store
	dir      string
	c        *client
	hot      chan job
	wake     chan struct{}
	inflight sync.Map
	failures map[job]int
	status   struct {
		sync.Mutex
		current string
		last    string
		err     string
	}
}

type job struct {
	kind string
	id   int64
}

func New(st *store.Store, cacheDir string) *Enricher {
	return &Enricher{
		st:       st,
		dir:      cacheDir,
		c:        newClient(),
		hot:      make(chan job, 512),
		wake:     make(chan struct{}, 1),
		failures: map[job]int{},
	}
}

// ImagePath returns the on-disk location of an entity image. variant is ""
// for the main image or "bg" for an artist background.
func (e *Enricher) ImagePath(kind string, id int64, variant string) string {
	name := fmt.Sprintf("%d.jpg", id)
	if variant != "" {
		name = fmt.Sprintf("%d-%s.jpg", id, variant)
	}
	return filepath.Join(e.dir, kind, name)
}

// Request asks for an entity to be enriched soon (non-blocking).
func (e *Enricher) Request(kind string, id int64) {
	j := job{kind, id}
	if _, loaded := e.inflight.LoadOrStore(j, true); loaded {
		return
	}
	select {
	case e.hot <- j:
	default:
		e.inflight.Delete(j)
	}
}

// Wake nudges the worker after new data arrived (e.g. an import).
func (e *Enricher) Wake() {
	select {
	case e.wake <- struct{}{}:
	default:
	}
}

func (e *Enricher) Status() map[string]any {
	e.status.Lock()
	defer e.status.Unlock()
	return map[string]any{"current": e.status.current, "last": e.status.last, "error": e.status.err, "enabled": e.enabled()}
}

func (e *Enricher) enabled() bool { return e.st.Setting("enrich_disabled") != "1" }

func (e *Enricher) Run(ctx context.Context) {
	for ctx.Err() == nil {
		// Hot items first.
		select {
		case j := <-e.hot:
			e.process(ctx, j)
			e.inflight.Delete(j)
			continue
		default:
		}
		if !e.enabled() {
			e.idle(ctx, time.Minute)
			continue
		}
		var batch []job
		if as, err := e.st.PendingArtists(5); err == nil {
			for _, a := range as {
				batch = append(batch, job{"artist", a.ID})
			}
		}
		if al, err := e.st.PendingAlbums(5); err == nil {
			for _, a := range al {
				batch = append(batch, job{"album", a.ID})
			}
		}
		if len(batch) == 0 {
			e.idle(ctx, 10*time.Minute)
			continue
		}
		progressed := false
		for _, j := range batch {
			if ctx.Err() != nil {
				return
			}
			// Interleave hot requests.
			for drained := false; !drained; {
				select {
				case h := <-e.hot:
					e.process(ctx, h)
					e.inflight.Delete(h)
				default:
					drained = true
				}
			}
			if e.process(ctx, j) {
				progressed = true
			}
		}
		if !progressed {
			e.idle(ctx, time.Minute)
		}
	}
}

func (e *Enricher) idle(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-e.wake:
	case j := <-e.hot:
		e.process(ctx, j)
		e.inflight.Delete(j)
	case <-time.After(d):
	}
}

// process enriches one entity and reports whether it is now done.
func (e *Enricher) process(ctx context.Context, j job) bool {
	var err error
	var label string
	switch j.kind {
	case "artist":
		var t *store.EnrichTarget
		var done bool
		if t, done, err = e.st.ArtistTarget(j.id); err == nil {
			if done {
				return true
			}
			label = t.Name
			e.setCurrent("artist: " + label)
			err = e.artist(ctx, t)
		}
	case "album":
		var t *store.EnrichTarget
		var done bool
		if t, done, err = e.st.AlbumTarget(j.id); err == nil {
			if done {
				return true
			}
			label = t.ArtistName + " – " + t.Name
			e.setCurrent("album: " + label)
			err = e.album(ctx, t)
		}
	}
	e.setCurrent("")
	if err != nil && !errors.Is(err, context.Canceled) {
		e.failures[j]++
		e.status.Lock()
		e.status.err = err.Error()
		e.status.Unlock()
		log.Printf("enrich %s %d (%s): %v", j.kind, j.id, label, err)
		if e.failures[j] >= 3 {
			// Give up for now; mark as enriched without data.
			delete(e.failures, j)
			if j.kind == "artist" {
				e.st.SaveArtistEnrichment(j.id, "", "", "", map[string]any{"error": err.Error()})
			} else {
				e.st.SaveAlbumEnrichment(j.id, "", "", "", "", map[string]any{"error": err.Error()})
			}
			return true
		}
		return false
	}
	e.status.Lock()
	e.status.last = label
	e.status.Unlock()
	return true
}

func (e *Enricher) setCurrent(s string) {
	e.status.Lock()
	e.status.current = s
	e.status.Unlock()
}

// soft turns "not found" into nil; other errors are kept.
func soft(err error) error {
	if errors.Is(err, errNotFound) {
		return nil
	}
	return err
}

func safeHTTPURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func hostMatches(raw, domain string) bool {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	h := strings.ToLower(u.Hostname())
	return h == domain || strings.HasSuffix(h, "."+domain)
}

func (e *Enricher) artist(ctx context.Context, t *store.EnrichTarget) error {
	info := map[string]any{}
	mbid := t.MBID
	if mbid != "" && !store.IsValidMBID(mbid) {
		mbid = ""
	}
	if mbid == "" {
		id, err := e.c.mbSearchArtist(ctx, t.Name)
		if soft(err) != nil {
			return err
		}
		if store.IsValidMBID(id) {
			mbid = id
		}
	}
	if mbid != "" {
		a, err := e.c.mbArtist(ctx, mbid)
		if soft(err) != nil {
			return err
		}
		if err == nil {
			info["mbid"] = mbid
			info["type"] = a.Type
			info["country"] = a.Country
			info["disambiguation"] = a.Disambiguation
			if a.Area != nil {
				info["area"] = a.Area.Name
			}
			if a.BeginArea != nil {
				info["begin_area"] = a.BeginArea.Name
			}
			info["begin"] = a.LifeSpan.Begin
			info["end"] = a.LifeSpan.End
			if g := topTags(a.Genres, 6); len(g) > 0 {
				info["genres"] = g
			}
			if tg := topTags(a.Tags, 8); len(tg) > 0 {
				info["tags"] = tg
			}
			links := map[string]string{}
			var wikidata string
			for _, r := range a.Relations {
				u := safeHTTPURL(r.URL.Resource)
				if u == "" {
					continue
				}
				switch {
				case r.Type == "wikidata":
					wikidata = u
				case r.Type == "official homepage":
					links["homepage"] = u
				case hostMatches(u, "bandcamp.com"):
					links["bandcamp"] = u
				case hostMatches(u, "discogs.com"):
					links["discogs"] = u
				case hostMatches(u, "open.spotify.com"):
					links["spotify"] = u
				case hostMatches(u, "soundcloud.com"):
					links["soundcloud"] = u
				case hostMatches(u, "youtube.com"):
					links["youtube"] = u
				case hostMatches(u, "last.fm"):
					links["lastfm"] = u
				case hostMatches(u, "instagram.com"):
					links["instagram"] = u
				}
			}
			links["musicbrainz"] = "https://musicbrainz.org/artist/" + mbid
			info["links"] = links
			if wikidata != "" {
				info["wikidata"] = wikidata
				lang := e.st.Setting("wiki_lang")
				if lang == "" {
					lang = "en"
				}
				if bio, page, err := e.c.wikipediaBio(ctx, wikidata, lang); err == nil && bio != "" {
					info["bio_lang"] = lang
					info["bio"] = bio
					if safePage := safeHTTPURL(page); safePage != "" {
						info["bio_url"] = safePage
					}
				}
			}
		}
	}

	var image, source string
	dst := e.ImagePath("artist", t.ID, "")
	if key := e.st.Setting("fanart_key"); key != "" && mbid != "" {
		fa, err := e.c.fanartArtist(ctx, key, mbid)
		if err == nil {
			if u := bestImage(fa.Thumbs); u != "" && e.c.download(ctx, e.c.fanart, u, dst) == nil {
				image, source = filepath.Base(dst), "fanart.tv"
			}
			if u := bestImage(fa.Backgrounds); u != "" && e.c.download(ctx, e.c.fanart, u, e.ImagePath("artist", t.ID, "bg")) == nil {
				info["background"] = true
			}
			if u := safeHTTPURL(bestImage(fa.Logos)); u != "" {
				info["logo"] = u
			}
		} else if soft(err) != nil {
			log.Printf("fanart.tv %s: %v", t.Name, err)
		}
	}
	dz, err := e.c.deezerArtist(ctx, t.Name)
	if err == nil {
		if u := safeHTTPURL(dz.Link); u != "" {
			info["deezer_url"] = u
		}
		info["deezer_fans"] = dz.NbFan
		if image == "" && dz.PictureXL != "" && !strings.Contains(dz.PictureXL, "/artist//") {
			if e.c.download(ctx, e.c.deezer, dz.PictureXL, dst) == nil {
				image, source = filepath.Base(dst), "deezer"
			}
		}
	} else if soft(err) != nil {
		return err
	}
	return e.st.SaveArtistEnrichment(t.ID, mbid, image, source, info)
}

func (e *Enricher) album(ctx context.Context, t *store.EnrichTarget) error {
	info := map[string]any{}
	rgid := t.RGMBID
	if rgid != "" && !store.IsValidMBID(rgid) {
		rgid = ""
	}
	releaseMBID := t.MBID
	if releaseMBID != "" && !store.IsValidMBID(releaseMBID) {
		releaseMBID = ""
	}
	artistMBID := t.ArtistMBID
	if artistMBID != "" && !store.IsValidMBID(artistMBID) {
		artistMBID = ""
	}
	var rg *mbReleaseGroup
	var err error
	fromSearch := false
	if rgid == "" && releaseMBID != "" {
		rg, err = e.c.mbReleaseGroupOfRelease(ctx, releaseMBID)
		if soft(err) != nil {
			return err
		}
		if rg != nil && store.IsValidMBID(rg.ID) {
			rgid = rg.ID
		}
	}
	if rgid == "" {
		rg, err = e.c.mbSearchReleaseGroup(ctx, t.ArtistName, artistMBID, t.Name)
		if soft(err) != nil {
			return err
		}
		if rg != nil && store.IsValidMBID(rg.ID) {
			rgid = rg.ID
			fromSearch = true
		}
	}
	// Fetch the full release group when we only have an id, or when search
	// returned tags (search results omit curated genres).
	if rgid != "" && (rg == nil || (fromSearch && len(rg.Genres) == 0 && len(rg.Tags) > 0)) {
		full, err := e.c.mbReleaseGroup(ctx, rgid)
		if soft(err) != nil {
			return err
		}
		if err == nil {
			rg = full
		}
	}
	if rg != nil && store.IsValidMBID(rg.ID) {
		info["release_group_mbid"] = rg.ID
		info["type"] = rg.PrimaryType
		info["secondary_types"] = rg.SecondaryTypes
		info["date"] = rg.FirstReleaseDate
		if len(rg.FirstReleaseDate) >= 4 {
			info["year"] = rg.FirstReleaseDate[:4]
		}
		if g := topTags(rg.Genres, 5); len(g) > 0 {
			info["genres"] = g
		}
		if tg := topTags(rg.Tags, 6); len(tg) > 0 {
			info["tags"] = tg
		}
		info["musicbrainz_url"] = "https://musicbrainz.org/release-group/" + rg.ID
	}

	var image, source string
	dst := e.ImagePath("album", t.ID, "")
	if rgid != "" {
		err := e.c.download(ctx, nil, "https://coverartarchive.org/release-group/"+rgid+"/front-500", dst)
		if err == nil {
			image, source = filepath.Base(dst), "coverartarchive"
		} else if soft(err) != nil {
			log.Printf("coverartarchive %s: %v", rgid, err)
		}
	}
	if image == "" && releaseMBID != "" {
		if e.c.download(ctx, nil, "https://coverartarchive.org/release/"+releaseMBID+"/front-500", dst) == nil {
			image, source = filepath.Base(dst), "coverartarchive"
		}
	}
	dz, err := e.c.deezerAlbum(ctx, t.ArtistName, t.Name)
	if err == nil {
		if u := safeHTTPURL(dz.Link); u != "" {
			info["deezer_url"] = u
		}
		if image == "" && dz.CoverXL != "" {
			if e.c.download(ctx, e.c.deezer, dz.CoverXL, dst) == nil {
				image, source = filepath.Base(dst), "deezer"
			}
		}
	} else if soft(err) != nil {
		return err
	}
	if image == "" && rgid != "" {
		if key := e.st.Setting("fanart_key"); key != "" && artistMBID != "" {
			if fa, err := e.c.fanartArtist(ctx, key, artistMBID); err == nil {
				if al, ok := fa.Albums[rgid]; ok {
					if u := bestImage(al.Covers); u != "" && e.c.download(ctx, e.c.fanart, u, dst) == nil {
						image, source = filepath.Base(dst), "fanart.tv"
					}
				}
			}
		}
	}
	if image == "" {
		os.Remove(dst)
	}
	return e.st.SaveAlbumEnrichment(t.ID, "", rgid, image, source, info)
}
