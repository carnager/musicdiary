package server

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"musicdiary/internal/store"
)

func TestJournal(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	if err := st.SetUserTimezone(1, "Europe/Berlin"); err != nil {
		t.Fatal(err)
	}
	type page struct {
		Days   []journalDay
		Totals map[string]int64
		Next   string
	}
	get := func(query string) (p page) {
		t.Helper()
		if err := json.Unmarshal([]byte(diaryRequest(t, s, "GET", "/api/diary/days?"+query, "", "", 200)), &p); err != nil {
			t.Fatal(err)
		}
		return
	}
	if p := get("period=all"); len(p.Days) != 0 || p.Next != "" {
		t.Fatal(p)
	}
	if me := getJSON(t, s, "/api/me", 200); me["journal"] != false {
		t.Fatal(me)
	}
	// 23:30 UTC is already the next day in Berlin.
	at := time.Date(2025, 3, 7, 23, 30, 0, 0, time.UTC).Unix()
	listens := []store.ListenInput{
		{Track: "Late", Artist: "Other", ListenedAt: at - 7200},
		{Track: "One", Artist: "Main", Album: "Record", ListenedAt: at},
		{Track: "Two", Artist: "Main", Album: "Record", ListenedAt: at + 60},
		{Track: "Three", Artist: "Other", ListenedAt: at + 120},
	}
	// Days with only listens, across the change to summer time.
	for i := range 45 {
		listens = append(listens, store.ListenInput{Track: "Daily", Artist: "Main", ListenedAt: time.Date(2025, 3, 10+i, 12, 0, 0, 0, time.UTC).Unix()})
	}
	if _, err := st.AddListens(context.Background(), 1, listens); err != nil {
		t.Fatal(err)
	}
	diaryRequest(t, s, "POST", "/api/video/history", `[
 {"movie":{"title":"Evening"},"watched_at":"2025-03-08T20:00:00Z"},
 {"show":{"title":"Series"},"episode":{"season":1,"number":2},"watched_at":"2025-03-08T10:00:00Z"},
 {"movie":{"title":"Older"},"watched_at":"2020-01-01T10:00:00Z"}]`, "", 201)
	if me := getJSON(t, s, "/api/me", 200); me["journal"] != true {
		t.Fatal(me)
	}

	var dates []string
	for query := "period=all"; ; {
		p := get(query)
		if p.Totals["track"] != 49 || p.Totals["movie"] != 2 || p.Totals["episode"] != 1 {
			t.Fatal(p.Totals)
		}
		for _, d := range p.Days {
			dates = append(dates, d.Date)
		}
		if p.Next == "" {
			break
		}
		if len(p.Days) != journalPage || len(dates) > 100 {
			t.Fatal(len(p.Days), len(dates))
		}
		query = "period=all&before=" + p.Next
	}
	if len(dates) != 48 || dates[0] != "2025-04-23" || strings.Join(dates[44:], " ") != "2025-03-10 2025-03-08 2025-03-07 2020-01-01" {
		t.Fatal(dates)
	}

	p := get("period=day&date=2025-03-08")
	if len(p.Days) != 1 || p.Totals["track"] != 3 {
		t.Fatal(p)
	}
	d := p.Days[0]
	if d.Music == nil || d.Music.Listens != 3 || d.Music.ArtistCount != 2 || d.Music.Artists[0].Name != "Main" || d.Music.Artists[0].Listens != 2 ||
		len(d.Music.Albums) != 1 || d.Music.Albums[0].Name != "Record" {
		t.Fatalf("%+v", d.Music)
	}
	if fmt.Sprint(d.Watches[0].Title, d.Watches[1].Title) != "SeriesEvening" {
		t.Fatal(d.Watches)
	}

	asc := get("period=all&order=asc")
	if asc.Days[0].Date != "2020-01-01" || asc.Days[0].Music != nil || asc.Days[2].Date != "2025-03-08" || asc.Days[2].Watches[0].Title != "Series" {
		t.Fatal(asc.Days[:3])
	}
	if more := get("period=all&order=asc&before=" + asc.Next); more.Days[0].Date <= asc.Next {
		t.Fatal(asc.Next, more.Days[0].Date)
	}
	getJSON(t, s, "/api/diary/days?before=oops", 400)
	getJSON(t, s, "/api/diary/days?order=up", 400)
}
