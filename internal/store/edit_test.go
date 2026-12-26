package store

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestMoveListens(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	other, err := st.CreateUser("other", "", false)
	if err != nil {
		t.Fatal(err)
	}
	const base = 1700000000
	input := []ListenInput{
		{Artist: "A feat. B", Track: "One", Album: "Album", ListenedAt: base, Client: "player"},
		{Artist: "A feat. B", Track: "One", Album: "Album", ListenedAt: base + 100},
		{Artist: "A", Track: "Two", ListenedAt: base + 200},
	}
	if _, err := st.AddListens(ctx, 1, input); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddListens(ctx, other.ID, input[:1]); err != nil {
		t.Fatal(err)
	}
	list := func(user int64) []Listen {
		t.Helper()
		ls, err := st.Listens(ctx, ListenQuery{UserID: user, Ascending: true})
		if err != nil {
			t.Fatal(err)
		}
		return ls
	}
	before := list(1)
	first, second := before[0], before[1]
	if err := st.SetLoved(ctx, 1, first.TrackID, true, base); err != nil {
		t.Fatal(err)
	}

	// The first listen takes the second one's old time.
	if _, err := st.EditListens(ctx, 1, []ListenEdit{{ID: first.ID, ListenedAt: base + 100}, {ID: second.ID, ListenedAt: base + 5000}}); err != nil {
		t.Fatal(err)
	}
	got := list(1)
	if got[0].ID != first.ID || got[0].ListenedAt != base+100 || got[0].Client != "player" || got[0].Album != "Album" || !got[0].Loved || got[2].ID != second.ID {
		t.Fatalf("%+v", got)
	}
	var plays, from, to int64
	for name, query := range map[string]string{
		"track":  "SELECT plays,first_listen,last_listen FROM user_tracks WHERE user_id=1 AND track_id=?",
		"album":  "SELECT plays,first_listen,last_listen FROM user_albums WHERE user_id=1 AND album_id=(SELECT album_id FROM listens WHERE user_id=1 AND track_id=? LIMIT 1)",
		"artist": "SELECT ua.plays,ua.first_listen,ua.last_listen FROM user_artists ua JOIN artists a ON a.id=ua.artist_id WHERE ua.user_id=1 AND a.name='B' AND ?>0",
	} {
		if err := st.db.QueryRow(query, first.TrackID).Scan(&plays, &from, &to); err != nil || plays != 2 || from != base+100 || to != base+5000 {
			t.Fatal(name, plays, from, to, err)
		}
	}

	for _, test := range []struct {
		edits []ListenEdit
		want  error
	}{
		{[]ListenEdit{{ID: first.ID, ListenedAt: base + 1}, {ID: second.ID, ListenedAt: base + 1}}, ErrListenConflict},
		{[]ListenEdit{{ID: first.ID, ListenedAt: base + 5000}}, ErrListenConflict},
		{[]ListenEdit{{ID: first.ID, ListenedAt: base + 1}, {ID: 999, ListenedAt: base}}, ErrNotFound},
		{[]ListenEdit{{ID: list(other.ID)[0].ID, ListenedAt: base + 1}}, ErrNotFound},
		{[]ListenEdit{{ID: first.ID, ListenedAt: time.Now().Unix() + 1000}}, ErrBadListenTime},
		{[]ListenEdit{{ID: first.ID, ListenedAt: 0}}, ErrBadListenTime},
	} {
		if _, err := st.EditListens(ctx, 1, test.edits); !errors.Is(err, test.want) {
			t.Fatal(test, err)
		}
		if now := list(1); now[0].ListenedAt != base+100 || now[2].ListenedAt != base+5000 {
			t.Fatal("a failed edit moved listens", now)
		}
	}

	n, err := st.DeleteListens(ctx, 1, []int64{first.ID, second.ID, list(other.ID)[0].ID, 999})
	if err != nil || n != 2 || len(list(1)) != 1 || len(list(other.ID)) != 1 {
		t.Fatal(n, err)
	}
}

func TestSearchListens(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.AddListens(ctx, 1, []ListenInput{
		{Artist: "Radiohead", Track: "Reckoner", Album: "In Rainbows", ListenedAt: 1700000000},
		{Artist: "Beck", Track: "100% Real", ListenedAt: 1700001000},
	}); err != nil {
		t.Fatal(err)
	}
	artist, err := st.Listens(ctx, ListenQuery{UserID: 1, Search: "radiohead"})
	if err != nil || len(artist) != 1 {
		t.Fatal(artist, err)
	}
	for term, want := range map[string]int{"RAINBOWS": 1, "radiohead reck": 1, "0% r": 1, "_": 0, "": 2, "  ": 2} {
		for _, id := range []int64{0, artist[0].ArtistID} {
			q := ListenQuery{UserID: 1, Search: term, ArtistID: id}
			rows, err := st.Listens(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			n, err := st.CountListens(ctx, q)
			if err != nil || int(n) != len(rows) || id == 0 && len(rows) != want {
				t.Fatal(term, id, n, len(rows), err)
			}
		}
	}
}

func TestRenameListens(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "test.db"), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	const base = 1700000000
	if _, err := st.AddListens(ctx, 1, []ListenInput{
		{Artist: "Artst", Track: "One", Album: "Album", ListenedAt: base, Client: "player", Extra: []byte(`{"isrc":"X","media_player":"p"}`)},
		{Artist: "Artst", Track: "One", Album: "Album", ListenedAt: base + 100},
		{Artist: "Artist", Track: "Two", ListenedAt: base + 200},
	}); err != nil {
		t.Fatal(err)
	}
	list := func() []Listen {
		t.Helper()
		ls, err := st.Listens(ctx, ListenQuery{UserID: 1, Ascending: true})
		if err != nil {
			t.Fatal(err)
		}
		return ls
	}
	was := list()
	st.SetLoved(ctx, 1, was[0].TrackID, true, base)
	text := func(s string) *string { return &s }

	// The heart stays while the misspelt track has listens left.
	if n, err := st.EditListens(ctx, 1, []ListenEdit{{ID: was[0].ID, Artist: text(" Artist ")}}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	got := list()
	if got[0].Artist != "Artist" || got[0].Track != "One" || got[0].Album != "Album" || got[0].ArtistID != was[2].ArtistID || got[0].Client != "player" || got[0].Loved || !got[1].Loved {
		t.Fatalf("%+v", got)
	}
	var extra string
	st.db.QueryRow("SELECT extra FROM listens WHERE id=?", was[0].ID).Scan(&extra)
	if extra != `{"media_player":"p"}` {
		t.Fatal(extra)
	}
	// It moves along with the last one, whose time changes as well.
	if n, err := st.EditListens(ctx, 1, []ListenEdit{{ID: was[1].ID, Artist: text("Artist"), Album: text(""), ListenedAt: base + 50}}); n != 1 || err != nil {
		t.Fatal(n, err)
	}
	if got = list(); !got[0].Loved || !got[1].Loved || got[1].Album != "" || got[1].ListenedAt != base+50 {
		t.Fatalf("%+v", got)
	}
	var left int
	st.db.QueryRow("SELECT count(*) FROM user_tracks WHERE track_id=?", was[0].TrackID).Scan(&left)
	if left != 0 {
		t.Fatal("the old track is still listed")
	}

	if n, err := st.EditListens(ctx, 1, []ListenEdit{{ID: was[1].ID, Track: text("ONE")}}); n != 0 || err != nil {
		t.Fatal(n, err)
	}
	for _, test := range []struct {
		edit ListenEdit
		want error
	}{
		{ListenEdit{ID: was[0].ID, Track: text(" ")}, ErrBadListenName},
		{ListenEdit{ID: was[0].ID}, ErrBadListenTime},
		{ListenEdit{ID: was[2].ID, Track: text("One"), ListenedAt: base}, ErrListenConflict},
	} {
		if _, err := st.EditListens(ctx, 1, []ListenEdit{test.edit}); !errors.Is(err, test.want) {
			t.Fatal(test.want, err)
		}
	}
}
