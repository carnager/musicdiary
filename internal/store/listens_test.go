package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestListensPaginationAndCount(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := time.Date(2025, 3, 10, 12, 0, 0, 0, time.UTC).Unix()
	ins := []ListenInput{
		{Artist: "Artist A", Track: "Song 1", Album: "Album 1", ListenedAt: base},
		{Artist: "Artist A", Track: "Song 2", Album: "Album 1", ListenedAt: base}, // same timestamp as Song 1
		{Artist: "Artist B", Track: "Other", Album: "Album B", ListenedAt: base + 60},
		{Artist: "Artist C feat. Artist A", Track: "Collab", Album: "Album C", ListenedAt: base + 120},
		{Artist: "Artist A", Track: "Song 3", Album: "Album 2", ListenedAt: base + 86400},
	}
	n, err := st.AddListens(ctx, 1, ins)
	if err != nil || n != 5 {
		t.Fatalf("AddListens: n=%d err=%v", n, err)
	}

	// Descending cursor pagination must visit all 5 listens without skipping ties.
	var descIDs []int64
	var curTS, curID int64
	for {
		page, err := st.Listens(ctx, ListenQuery{
			UserID:         1,
			Limit:          2,
			CursorBefore:   curTS,
			CursorBeforeID: curID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, l := range page {
			descIDs = append(descIDs, l.ID)
		}
		last := page[len(page)-1]
		curTS, curID = last.ListenedAt, last.ID
	}
	if len(descIDs) != 5 {
		t.Fatalf("desc pagination visited %d listens, want 5", len(descIDs))
	}

	// Ascending cursor pagination must visit the exact reverse order.
	var ascIDs []int64
	curTS, curID = 0, 0
	for {
		page, err := st.Listens(ctx, ListenQuery{
			UserID:        1,
			Limit:         2,
			Ascending:     true,
			CursorAfter:   curTS,
			CursorAfterID: curID,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(page) == 0 {
			break
		}
		for _, l := range page {
			ascIDs = append(ascIDs, l.ID)
		}
		last := page[len(page)-1]
		curTS, curID = last.ListenedAt, last.ID
	}
	if len(ascIDs) != 5 {
		t.Fatalf("asc pagination visited %d listens, want 5", len(ascIDs))
	}
	for i := range descIDs {
		if descIDs[i] != ascIDs[len(ascIDs)-1-i] {
			t.Fatalf("asc order is not reverse of desc: desc=%v asc=%v", descIDs, ascIDs)
		}
	}

	// Artist A filter includes the featured collaboration (4 listens total).
	res, err := st.Search(ctx, 1, "Artist A", 5)
	if err != nil || len(res.Artists) == 0 {
		t.Fatalf("Search Artist A: %v", err)
	}
	artistA := res.Artists[0].ID

	q := ListenQuery{UserID: 1, ArtistID: artistA, Limit: 2}
	cnt, err := st.CountListens(ctx, q)
	if err != nil || cnt != 4 {
		t.Fatalf("CountListens(Artist A) = %d, %v; want 4", cnt, err)
	}
	page1, err := st.Listens(ctx, q)
	if err != nil || len(page1) != 2 {
		t.Fatalf("Artist A page1: len=%d err=%v", len(page1), err)
	}
	// Cursor must not affect CountListens.
	q.CursorBefore = page1[1].ListenedAt
	q.CursorBeforeID = page1[1].ID
	if cnt2, err := st.CountListens(ctx, q); err != nil || cnt2 != 4 {
		t.Fatalf("CountListens with cursor = %d, %v; want 4", cnt2, err)
	}
	page2, err := st.Listens(ctx, q)
	if err != nil || len(page2) != 2 {
		t.Fatalf("Artist A page2: len=%d err=%v", len(page2), err)
	}
	if page2[0].ID == page1[1].ID {
		t.Fatalf("duplicate listen across artist pages")
	}

	// Time window + artist filter.
	day1End := time.Date(2025, 3, 11, 0, 0, 0, 0, time.UTC).Unix()
	if cntDay1, err := st.CountListens(ctx, ListenQuery{UserID: 1, ArtistID: artistA, Min: base, Max: day1End}); err != nil || cntDay1 != 3 {
		t.Fatalf("CountListens(Artist A day 1) = %d, %v; want 3", cntDay1, err)
	}
}

func TestArtistTracksPagination(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	base := int64(1700000000)
	ins := []ListenInput{
		{Artist: "Band", Track: "Bravo", ListenedAt: base},
		{Artist: "Band", Track: "Alpha", ListenedAt: base + 60},
		{Artist: "Band", Track: "Charlie", ListenedAt: base + 120},
		{Artist: "Band", Track: "Charlie", ListenedAt: base + 180},
		{Artist: "Guest feat. Band", Track: "Delta", ListenedAt: base + 240},
	}
	if _, err := st.AddListens(ctx, 1, ins); err != nil {
		t.Fatal(err)
	}
	res, _ := st.Search(ctx, 1, "Band", 5)
	artistID := res.Artists[0].ID

	p1, total, err := st.ArtistTracks(ctx, 1, artistID, 2, 0)
	if err != nil || total != 4 || len(p1) != 2 {
		t.Fatalf("page1: len=%d total=%d err=%v", len(p1), total, err)
	}
	p2, total2, err := st.ArtistTracks(ctx, 1, artistID, 2, 2)
	if err != nil || total2 != 4 || len(p2) != 2 {
		t.Fatalf("page2: len=%d total=%d err=%v", len(p2), total2, err)
	}
	got := []string{p1[0].Title, p1[1].Title, p2[0].Title, p2[1].Title}
	want := []string{"Charlie", "Alpha", "Bravo", "Delta"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("tracks order = %v, want %v", got, want)
		}
	}
}

func TestTimelineBucketDates(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Leap-year February 2024 should end on 2024-02-29.
	rg := Range{
		From:   time.Date(2024, 2, 1, 0, 0, 0, 0, time.UTC).Unix(),
		To:     time.Date(2024, 4, 1, 0, 0, 0, 0, time.UTC).Unix(),
		Bucket: "month",
	}
	tl, err := st.Timeline(ctx, 1, rg, "month", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Buckets) != 2 {
		t.Fatalf("got %d buckets, want 2", len(tl.Buckets))
	}
	if tl.Buckets[0].From != "2024-02-01" || tl.Buckets[0].To != "2024-02-29" {
		t.Errorf("Feb 2024 bucket = %s..%s, want 2024-02-01..2024-02-29", tl.Buckets[0].From, tl.Buckets[0].To)
	}
	if tl.Buckets[1].From != "2024-03-01" || tl.Buckets[1].To != "2024-03-31" {
		t.Errorf("Mar 2024 bucket = %s..%s, want 2024-03-01..2024-03-31", tl.Buckets[1].From, tl.Buckets[1].To)
	}
}

func TestMBIDValidation(t *testing.T) {
	valid := "a74b1b7f-71a5-4011-9441-d0b5e4122711"
	if got := firstMBID(" " + valid + ",other"); got != valid {
		t.Fatalf("firstMBID valid = %q, want %q", got, valid)
	}
	for _, bad := range []string{
		"../../../../etc/passwd?a=12345678901", // 36 chars path traversal
		"a74b1b7f-71a5-4011-9441-d0b5e412271g", // non-hex char
		"a74b1b7f_71a5_4011_9441_d0b5e4122711", // wrong separators
		"short",
	} {
		if got := firstMBID(bad); got != "" {
			t.Fatalf("firstMBID(%q) = %q, want empty", bad, got)
		}
	}
}
