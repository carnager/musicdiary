package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"musicdiary/internal/store"
)

type Biography struct {
	Text string `json:"bio"`
	Page string `json:"bio_url"`
}

// Biography resolves a viewer's preferred language without changing the
// default biography in the shared MusicBrainz artist record.
func (e *Enricher) Biography(ctx context.Context, a *store.Artist, lang string) Biography {
	var info struct {
		Biography
		Language string `json:"bio_lang"`
		Wikidata string `json:"wikidata"`
	}
	if json.Unmarshal(a.Info, &info) != nil {
		return Biography{}
	}
	fallback := info.Biography
	if lang == "" {
		lang = e.st.Setting("wiki_lang")
	}
	if !wikiLangRe.MatchString(lang) {
		lang = "en"
	}
	if info.Language == lang || (info.Language == "" && strings.HasPrefix(fallback.Page, "https://"+lang+".wikipedia.org/")) {
		return fallback
	}
	var cached Biography
	var at int64
	err := e.st.DB().QueryRowContext(ctx, "SELECT bio,page,fetched_at FROM artist_bios WHERE artist_id=? AND language=?", a.ID, lang).Scan(&cached.Text, &cached.Page, &at)
	if err == nil {
		if cached.Text != "" {
			fallback = cached
		}
		if time.Since(time.Unix(at, 0)) < 30*24*time.Hour {
			return fallback
		}
	}
	if !e.enabled() {
		return fallback
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Older artist records saved the summary but not the Wikidata relation.
	// Recover just that link, without resetting artwork or listening statistics.
	if info.Wikidata == "" && a.MBID != nil && store.IsValidMBID(*a.MBID) {
		artist, err := e.c.mbArtist(ctx, *a.MBID)
		if err != nil {
			return fallback
		}
		for _, rel := range artist.Relations {
			if rel.Type == "wikidata" {
				info.Wikidata = rel.URL.Resource
				break
			}
		}
	}
	text, page, err := e.c.wikipediaBio(ctx, info.Wikidata, lang)
	if err != nil && !errors.Is(err, errNotFound) {
		return fallback
	}
	page = safeHTTPURL(page)
	// A failed cache write should not discard a usable provider response.
	_, _ = e.st.DB().ExecContext(ctx, `INSERT INTO artist_bios(artist_id,language,bio,page,fetched_at) VALUES(?,?,?,?,?)
 ON CONFLICT(artist_id,language) DO UPDATE SET bio=excluded.bio,page=excluded.page,fetched_at=excluded.fetched_at`, a.ID, lang, text, page, time.Now().Unix())
	if text == "" {
		return fallback
	}
	return Biography{Text: text, Page: page}
}
