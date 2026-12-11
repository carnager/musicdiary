package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSettleNowPlaying(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "md.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	now := time.Now().Unix()
	playing := func() string {
		np, err := st.NowPlaying(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if np == nil {
			return ""
		}
		return np.Track
	}
	submit := func(track string, at int64, durMs int64) {
		ins := []ListenInput{{Artist: "Levellers", Track: track, ListenedAt: at, DurationMs: durMs}}
		if _, err := st.AddListens(ctx, 1, ins); err != nil {
			t.Fatal(err)
		}
		if err := st.SettleNowPlaying(ctx, 1, ins); err != nil {
			t.Fatal(err)
		}
	}

	if err := st.SetNowPlaying(ctx, 1, ListenInput{Artist: "Levellers", Track: "One Way"}); err != nil {
		t.Fatal(err)
	}

	// the scrobble of the playing track arrives halfway through: keep showing it
	submit("One Way", now, 240000)
	if got := playing(); got != "One Way" {
		t.Fatalf("after own scrobble: playing %q, want One Way", got)
	}
	var exp int64
	st.db.QueryRow(`SELECT expires_at - started_at FROM now_playing`).Scan(&exp)
	if exp != 270 {
		t.Errorf("expiry after scrobble with duration: %ds, want 270", exp)
	}

	// a late scrobble of the track before it changes nothing
	submit("Battle of the Beanfield", now-300, 0)
	if got := playing(); got != "One Way" {
		t.Fatalf("after earlier track: playing %q, want One Way", got)
	}

	// a track that started later means the playing one is over
	submit("Fifteen Years", now+240, 0)
	if got := playing(); got != "" {
		t.Fatalf("after next track: playing %q, want nothing", got)
	}
}
