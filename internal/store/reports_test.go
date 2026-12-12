package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestReportWeekMonthYear(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// Populate listens across two months of 2025, with a clear repeat day in March.
	mar15 := time.Date(2025, 3, 15, 20, 0, 0, 0, time.UTC) // Saturday evening
	feb10 := time.Date(2025, 2, 10, 14, 0, 0, 0, time.UTC)
	ins := []ListenInput{
		{Artist: "Boards of Canada", Track: "Roygbiv", Album: "Music Has the Right to Children", ListenedAt: feb10.Unix()},
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: mar15.Unix()},
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: mar15.Add(5 * time.Minute).Unix()},
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: mar15.Add(10 * time.Minute).Unix()},
		{Artist: "Radiohead", Track: "Nude", Album: "In Rainbows", ListenedAt: mar15.Add(15 * time.Minute).Unix()},
	}
	if _, err := st.AddListens(ctx, 1, ins); err != nil {
		t.Fatal(err)
	}

	// Year report
	rYear, err := st.ParseRange(1, "year", "2025-06-01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := st.Report(ctx, 1, rYear)
	if err != nil {
		t.Fatalf("Report(year): %v", err)
	}
	if rep.Overview.Current.Listens != 5 {
		t.Fatalf("year listens = %d, want 5", rep.Overview.Current.Listens)
	}
	if len(rep.Artists) != 2 || rep.Artists[0].Name != "Radiohead" {
		t.Fatalf("unexpected year artists: %+v", rep.Artists)
	}
	if rep.Highlights.RepeatDay == nil || rep.Highlights.RepeatDay.Title != "Reckoner" || rep.Highlights.RepeatDay.Plays != 3 || rep.Highlights.RepeatDay.Date != "2025-03-15" {
		t.Fatalf("unexpected repeat_day: %+v", rep.Highlights.RepeatDay)
	}
	if rep.Highlights.DayPart != "Evening listener" {
		t.Fatalf("day_part = %q, want Evening listener", rep.Highlights.DayPart)
	}
	if rep.Highlights.TopArtistShare < 0.79 || rep.Highlights.TopArtistShare > 0.81 {
		t.Fatalf("top_artist_share = %f, want ~0.8", rep.Highlights.TopArtistShare)
	}
	if len(rep.Highlights.MonthlyTop) != 12 {
		t.Fatalf("monthly_top len = %d, want 12", len(rep.Highlights.MonthlyTop))
	}
	if rep.Highlights.MonthlyTop[1].Artist != "Boards of Canada" || rep.Highlights.MonthlyTop[2].Artist != "Radiohead" {
		t.Fatalf("unexpected monthly_top Feb/Mar: %+v / %+v", rep.Highlights.MonthlyTop[1], rep.Highlights.MonthlyTop[2])
	}
	if len(rep.Highlights.Milestones) != 1 || rep.Highlights.Milestones[0].Number != 1 {
		t.Fatalf("unexpected milestones in year report: %+v", rep.Highlights.Milestones)
	}

	// Empty week report should have non-nil slices.
	rEmpty, err := st.ParseRange(1, "week", "2024-01-01", "", "")
	if err != nil {
		t.Fatal(err)
	}
	emptyRep, err := st.Report(ctx, 1, rEmpty)
	if err != nil {
		t.Fatalf("Report(empty week): %v", err)
	}
	if emptyRep.Artists == nil || emptyRep.Albums == nil || emptyRep.Tracks == nil || emptyRep.Highlights.MonthlyTop == nil || emptyRep.Highlights.Milestones == nil {
		t.Fatalf("expected non-nil slices in empty report: %+v", emptyRep)
	}
}
