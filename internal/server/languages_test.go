package server

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestAccountLanguages(t *testing.T) {
	srv, st := newModuleServer(t, "music,video")
	if err := st.SetUserPassword(1, HashPassword("password")); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting("wiki_lang", "en"); err != nil {
		t.Fatal(err)
	}
	other, err := st.CreateUser("alice", HashPassword("alicepass"), false)
	if err != nil {
		t.Fatal(err)
	}
	admin := loginUser(t, srv, "me", "password")
	alice := loginUser(t, srv, "alice", "alicepass")
	save := func(body string, want int) {
		t.Helper()
		r := authedReq(srv, "PUT", "/api/settings", body, alice)
		if r.Code != want {
			t.Fatal(r.Code, r.Body.String())
		}
	}
	save(`{"wiki_lang":"de"}`, 403)
	save(`{"wikipedia_language":"de.example.org","tmdb_language":"en-US"}`, 400)
	save(`{"wikipedia_language":"fr","tmdb_language":"de&api_key=x"}`, 400)
	if got := st.UserLanguages(other.ID); got != (store.Languages{}) {
		t.Fatal(got)
	}
	save(`{"wikipedia_language":" DE ","tmdb_language":"de-de"}`, 200)
	save(`{"tmdb_language":"pt-br"}`, 200)
	for _, path := range []string{"/api/me", "/api/settings"} {
		res := authedReq(srv, "GET", path, "", alice)
		var settings map[string]any
		if err := json.Unmarshal(res.Body.Bytes(), &settings); err != nil || settings["wikipedia_language"] != "de" || settings["tmdb_language"] != "pt-BR" {
			t.Fatal(err, res.Body.String())
		}
	}
	if st.Setting("wiki_lang") != "en" || st.UserLanguages(1) != (store.Languages{}) {
		t.Fatal("preferences leaked")
	}
	if _, err := st.AddListens(t.Context(), 1, []store.ListenInput{{Artist: "Artist", Track: "Track", ListenedAt: time.Now().Unix()}}); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveArtistEnrichment(1, "", "", "", map[string]string{"bio": "Default bio", "bio_lang": "en"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.DB().Exec("INSERT INTO artist_bios VALUES(1,'de','German bio','',?)", time.Now().Unix()); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		admin bool
		want  string
	}{{false, "German bio"}, {true, "Default bio"}, {false, "German bio"}} {
		session := alice
		if test.admin {
			session = admin
		}
		res := authedReq(srv, "GET", "/api/artists/1/bio", "", session)
		if res.Code != 200 || !strings.Contains(res.Body.String(), test.want) {
			t.Fatal(res.Code, res.Body.String())
		}
	}
	save(`{"wikipedia_language":"","tmdb_language":""}`, 200)
	if st.UserLanguages(other.ID) != (store.Languages{}) {
		t.Fatal("reset failed")
	}
}
