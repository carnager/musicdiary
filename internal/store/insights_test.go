package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestInsightsTagsMilestonesAndCollaborators(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	y2024 := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC).Unix()
	y2025 := time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC).Unix()

	ins := []ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: y2024},
		{Artist: "Radiohead", Track: "Weird Fishes", Album: "In Rainbows", ListenedAt: y2024 + 300},
		{Artist: "Radiohead", Track: "Paranoid Android", Album: "OK Computer", ListenedAt: y2025},
		{Artist: "Janelle Monáe feat. Big Boi", Track: "Tightrope", Album: "The ArchAndroid", ListenedAt: y2025 + 300},
		{Artist: "Janelle Monáe feat. Big Boi", Track: "Tightrope", Album: "The ArchAndroid", ListenedAt: y2025 + 600},
	}
	if n, err := st.AddListens(ctx, 1, ins); err != nil || n != 5 {
		t.Fatalf("AddListens: n=%d err=%v", n, err)
	}

	// Enrich artists & albums with genres, areas, and release years.
	rh, _ := st.Search(ctx, 1, "Radiohead", 1)
	jm, _ := st.Search(ctx, 1, "Janelle", 1)
	rhID := rh.Artists[0].ID
	jmID := jm.Artists[0].ID

	st.SaveArtistEnrichment(rhID, "", "", "", map[string]any{
		"genres":  []string{"Alternative Rock", "Art Rock"},
		"tags":    []string{"seen live", "rollingstone.de"},
		"area":    "United Kingdom",
		"country": "GB",
	})
	st.SaveArtistEnrichment(jmID, "", "", "", map[string]any{
		"genres":  []string{"Funk", "Art Pop"},
		"area":    "United States",
		"country": "US",
	})

	alIR, _ := st.Search(ctx, 1, "In Rainbows", 1)
	alOK, _ := st.Search(ctx, 1, "OK Computer", 1)
	alAA, _ := st.Search(ctx, 1, "ArchAndroid", 1)
	st.SaveAlbumEnrichment(alIR.Albums[0].ID, "", "", "", "", map[string]any{"year": "2007"})
	st.SaveAlbumEnrichment(alOK.Albums[0].ID, "", "", "", "", map[string]any{"year": "1997"})
	st.SaveAlbumEnrichment(alAA.Albums[0].ID, "", "", "", "", map[string]any{"year": "2010", "genres": []string{"psychedelic soul"}})

	// Insights (all time)
	allRange, _ := st.ParseRange(1, "all", "", "", "")
	in, err := st.Insights(ctx, 1, allRange)
	if err != nil {
		t.Fatal(err)
	}
	if in.TotalListens != 5 || in.TaggedArtists != 2 || in.DatedAlbums != 3 {
		t.Fatalf("unexpected insights totals: %+v", in)
	}
	if len(in.Genres) == 0 || in.Genres[0].Name != "alternative rock" || in.Genres[0].Plays != 3 {
		t.Fatalf("unexpected top genre: %+v", in.Genres)
	}
	for _, g := range in.Genres {
		if g.Name == "seen live" || g.Name == "rollingstone.de" {
			t.Fatalf("non-genre tag leaked into Insights.Genres: %+v", in.Genres)
		}
	}
	if in.OldestAlbum == nil || in.OldestAlbum.Year != 1997 || in.NewestAlbum == nil || in.NewestAlbum.Year != 2010 {
		t.Fatalf("unexpected oldest/newest: %+v / %+v", in.OldestAlbum, in.NewestAlbum)
	}
	if len(in.Countries) != 2 || in.Countries[0].Name != "United Kingdom" {
		t.Fatalf("unexpected countries: %+v", in.Countries)
	}

	// Tag detail (artist genre + album-only genre + unknown tag)
	td, err := st.TagDetail(ctx, 1, "Art Rock", allRange, 10)
	if err != nil || td.Plays != 3 || td.ArtistsTotal != 1 || td.AlbumsTotal != 2 {
		t.Fatalf("TagDetail(Art Rock): %+v err=%v", td, err)
	}
	tdAlbum, err := st.TagDetail(ctx, 1, "psychedelic soul", allRange, 10)
	if err != nil || tdAlbum.AlbumsTotal != 1 || tdAlbum.Plays != 2 || tdAlbum.Artists == nil || len(tdAlbum.Artists) != 0 {
		t.Fatalf("TagDetail(album-only): %+v err=%v", tdAlbum, err)
	}
	tdNone, err := st.TagDetail(ctx, 1, "nonexistent", allRange, 10)
	if err != nil || tdNone.Artists == nil || tdNone.Albums == nil {
		t.Fatalf("TagDetail(none): %+v err=%v", tdNone, err)
	}

	// Collaborators
	collabs, err := st.ArtistCollaborators(ctx, 1, jmID, nil, 10)
	if err != nil || len(collabs) != 1 || collabs[0].Name != "Big Boi" || collabs[0].Plays != 2 || collabs[0].Tracks != 1 {
		t.Fatalf("ArtistCollaborators: %+v err=%v", collabs, err)
	}

	// Entity period stats + tracks/albums in 2025 only
	r2025, _ := st.ParseRange(1, "year", "2025-01-01", "", "")
	es, err := st.EntityPeriodStats(ctx, 1, "artist_id", rhID, r2025)
	if err != nil || es.Plays != 1 {
		t.Fatalf("EntityPeriodStats(2025): %+v err=%v", es, err)
	}
	als2025, err := st.ArtistAlbumsInRange(ctx, 1, rhID, r2025)
	if err != nil || len(als2025) != 1 || als2025[0].Title != "OK Computer" {
		t.Fatalf("ArtistAlbumsInRange(2025): %+v err=%v", als2025, err)
	}
	trs2025, trTotal, err := st.ArtistTracksInRange(ctx, 1, rhID, r2025, 10, 0)
	if err != nil || trTotal != 1 || len(trs2025) != 1 || trs2025[0].Title != "Paranoid Android" {
		t.Fatalf("ArtistTracksInRange(2025): %+v total=%d err=%v", trs2025, trTotal, err)
	}

	// Milestones
	ms, err := st.Milestones(ctx, 1)
	if err != nil || ms.Total != 5 || ms.Next != 100 || len(ms.Items) != 1 || ms.Items[0].Number != 1 || ms.Items[0].Listen.Track != "Reckoner" {
		t.Fatalf("Milestones: %+v err=%v", ms, err)
	}

	// Streaming export
	var exported []string
	if err := st.ExportListens(ctx, ListenQuery{UserID: 1, ArtistID: rhID, Ascending: true}, func(l Listen) error {
		exported = append(exported, l.Track)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(exported) != 3 || exported[0] != "Reckoner" || exported[2] != "Paranoid Android" {
		t.Fatalf("ExportListens: %v", exported)
	}
}

func TestTopIsNewVsReturning(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ts := func(y int, m time.Month, d int) int64 {
		return time.Date(y, m, d, 12, 0, 0, 0, time.UTC).Unix()
	}
	ins := []ListenInput{
		// Returning artist: first heard in 2006, skipped Nov 2026, played in Dec 2026.
		{Artist: "Old Favorite", Track: "Classic", Album: "Debut", ListenedAt: ts(2006, 5, 1)},
		{Artist: "Old Favorite", Track: "Classic", Album: "Debut", ListenedAt: ts(2026, 12, 5)},
		{Artist: "Old Favorite", Track: "Classic", Album: "Debut", ListenedAt: ts(2026, 12, 6)},
		// Continuing artist: played in Nov 2026 and Dec 2026.
		{Artist: "Steady Band", Track: "Hit", Album: "LP", ListenedAt: ts(2026, 11, 10)},
		{Artist: "Steady Band", Track: "Hit", Album: "LP", ListenedAt: ts(2026, 12, 7)},
		// Brand-new artist: first ever listen in Dec 2026.
		{Artist: "Fresh Act", Track: "First", Album: "EP", ListenedAt: ts(2026, 12, 8)},
	}
	if _, err := st.AddListens(ctx, 1, ins); err != nil {
		t.Fatal(err)
	}

	rDec, err := st.ParseRange(1, "month", "2026-12-01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"artists", "albums", "tracks"} {
		top, err := st.Top(ctx, 1, kind, rDec, 10, 0)
		if err != nil {
			t.Fatalf("Top(%s): %v", kind, err)
		}
		if len(top.Items) != 3 {
			t.Fatalf("Top(%s): got %d items, want 3", kind, len(top.Items))
		}
		byName := map[string]TopItem{}
		for _, it := range top.Items {
			byName[it.Name] = it
		}
		oldKey := map[string]string{"artists": "Old Favorite", "albums": "Debut", "tracks": "Classic"}[kind]
		steadyKey := map[string]string{"artists": "Steady Band", "albums": "LP", "tracks": "Hit"}[kind]
		freshKey := map[string]string{"artists": "Fresh Act", "albums": "EP", "tracks": "First"}[kind]

		if it := byName[oldKey]; it.PrevRank != nil || it.IsNew {
			t.Errorf("%s %q: got PrevRank=%v IsNew=%v, want nil/false", kind, oldKey, it.PrevRank, it.IsNew)
		}
		if it := byName[steadyKey]; it.PrevRank == nil || it.IsNew {
			t.Errorf("%s %q: got PrevRank=%v IsNew=%v, want non-nil/false", kind, steadyKey, it.PrevRank, it.IsNew)
		}
		if it := byName[freshKey]; it.PrevRank != nil || !it.IsNew {
			t.Errorf("%s %q: got PrevRank=%v IsNew=%v, want nil/true", kind, freshKey, it.PrevRank, it.IsNew)
		}
	}

	rAll, err := st.ParseRange(1, "all", "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	allTop, err := st.Top(ctx, 1, "artists", rAll, 10, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range allTop.Items {
		if it.IsNew {
			t.Errorf("all-time artist %q unexpectedly marked IsNew", it.Name)
		}
	}
}
