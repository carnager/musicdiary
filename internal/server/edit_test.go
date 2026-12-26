package server

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"musicdiary/internal/diary"
	"musicdiary/internal/store"
)

func TestBulkListenEdits(t *testing.T) {
	s, st := newModuleServer(t, "music")
	if _, err := st.AddListens(context.Background(), 1, []store.ListenInput{
		{Artist: "Artist", Track: "One", ListenedAt: 1700000000},
		{Artist: "Artist", Track: "Two", ListenedAt: 1700000300},
	}); err != nil {
		t.Fatal(err)
	}
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/listens"+path, body, "", status)
	}
	call("PATCH", "", `[{"id":1,"listened_at":1600000000},{"id":2,"listened_at":1600000300}]`, 200)
	if got := call("GET", "?period=year&date=2020-02-02", "", 200); !strings.Contains(got, `"total":2`) || !strings.Contains(got, `"label":"2020"`) {
		t.Fatal(got)
	}
	call("PATCH", "/1", `{"listened_at":1650000000}`, 200)
	if got := call("GET", "?from=2022-01-01", "", 200); !strings.Contains(got, `"total":1`) || !strings.Contains(got, `"label":"from 1 Jan 2022"`) {
		t.Fatal(got)
	}
	if got := diaryRequest(t, s, "GET", "/api/export?format=csv&q=two&period=all", "", "", 200); !strings.Contains(got, "Two") || strings.Contains(got, "One") {
		t.Fatal(got)
	}
	if got := call("PATCH", "", `[{"id":1,"album":"LP"},{"id":2,"album":"LP","track":"Too"}]`, 200); !strings.Contains(got, `"updated":2`) {
		t.Fatal(got)
	}
	if got := call("GET", "?q=lp&period=all", "", 200); !strings.Contains(got, `"total":2`) || !strings.Contains(got, `"Too"`) {
		t.Fatal(got)
	}
	call("PATCH", "/2", `{"track":"Two","album":""}`, 200)
	call("PATCH", "/1", `{"artist":" "}`, 400)
	call("PATCH", "/1", `{}`, 400)
	call("PATCH", "", `[]`, 400)
	call("PATCH", "/1", `{"listened_at":4000000000}`, 400)
	call("PATCH", "/9", `{"listened_at":1650000000}`, 404)
	call("GET", "?period=nope", "", 400)
	call("DELETE", "", `{}`, 400)
	if got := call("DELETE", "", `{"ids":[1,2,3]}`, 200); !strings.Contains(got, `"deleted":2`) {
		t.Fatal(got)
	}
}

func TestBulkWatchEdits(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	call("POST", "history", `[
 {"movie":{"title":"Film","ids":{"imdb":"tt1","tmdb":42}},"watched_at":"2020-01-01T10:00:00Z"},
 {"movie":{"ids":{"tmdb":42}},"watched_at":"2020-01-02T10:00:00Z"},
 {"show":{"title":"Series","year":2019},"episode":{"season":1,"number":1,"title":"Pilot"},"watched_at":"2020-01-03T10:00:00Z"},
 {"show":{"title":"Series","year":2019},"episode":{"season":1,"number":2},"watched_at":"2020-01-03T10:00:00Z"}
]`, 201)
	times := func() string {
		t.Helper()
		var rows []struct {
			ID int64
			At string `json:"watched_at"`
		}
		if err := json.Unmarshal([]byte(call("GET", "history?order=asc", "", 200)), &rows); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, fmt.Sprint(r.ID, "@", r.At[8:10]))
		}
		return strings.Join(out, " ")
	}
	// Watches of one title can trade places.
	call("PATCH", "history", `[{"id":1,"watched_at":"2020-01-02T10:00:00Z"},{"id":2,"watched_at":"2020-01-01T10:00:00Z"},{"id":4,"watched_at":"2020-01-05T10:00:00Z"}]`, 204)
	if got := times(); got != "2@01 1@02 3@03 4@05" {
		t.Fatal(got)
	}
	// Rows 1 and 2 are one film under different IDs. A failed batch changes nothing.
	call("PATCH", "history", `[{"id":4,"watched_at":"2020-01-09T10:00:00Z"},{"id":1,"watched_at":"2020-01-01T10:00:00Z"}]`, 409)
	call("PATCH", "history", `[{"id":2,"watched_at":"2020-01-09T10:00:00Z"},{"id":1,"watched_at":"2020-01-09T10:00:00Z"}]`, 409)
	call("PATCH", "history", `[{"id":4,"watched_at":"2020-01-09T10:00:00Z"},{"id":77,"watched_at":"2020-01-09T10:00:00Z"}]`, 404)
	call("PATCH", "history", `[{"id":4}]`, 400)
	call("PATCH", "history", `[]`, 400)
	if got := times(); got != "2@01 1@02 3@03 4@05" {
		t.Fatal(got)
	}

	rows, err := csv.NewReader(strings.NewReader(call("GET", "history?format=csv&kind=episode&q=pilot", "", 200))).ReadAll()
	if err != nil || len(rows) != 2 || strings.Join(rows[1][2:8], ",") != "episode,Series,2019,1,1,Pilot" {
		t.Fatal(rows, err)
	}
	if got := call("GET", "history?period=day&date=2020-01-05", "", 200); strings.Count(got, "watched_at") != 1 {
		t.Fatal(got)
	}
	call("GET", "history?format=xml", "", 400)

	info := getJSON(t, s, "/api/video/title/history/3", 200)
	ep := info["episodes"].([]any)[1].(map[string]any)["watches"].([]any)[0].(map[string]any)
	if ep["id"] != float64(4) || ep["at"] != float64(1578218400) {
		t.Fatal(ep)
	}
	call("DELETE", "history", `{"ids":[]}`, 400)
	if got := call("DELETE", "history", `{"ids":[1,2,77]}`, 200); !strings.Contains(got, `"deleted":2`) {
		t.Fatal(got)
	}
}

func TestFinishWithDate(t *testing.T) {
	s, _ := newModuleServer(t, "video")
	token := videoDevice(t, s, false)
	call := func(method, path, body string, status int) string {
		t.Helper()
		return diaryRequest(t, s, method, "/api/video/"+path, body, "", status)
	}
	diaryRequest(t, s, "POST", "/trakt/scrobble/pause", `{"movie":{"title":"Film"},"progress":42}`, token, 201)
	if got := call("POST", "finish/progress/1?link=1", `{"watched_at":"2020-01-01T10:00:00Z"}`, 200); !strings.Contains(got, `"history_id":1`) {
		t.Fatal(got)
	}
	if got := call("GET", "progress", "", 200); !strings.Contains(got, `"progress":42`) {
		t.Fatal("a backdated watch cleared a newer resume point", got)
	}
	call("POST", "finish/history/1", `{"watched_at":"2020-01-01T10:00:00Z"}`, 409)
	call("POST", "finish/history/1", `{"watched_at":"2200-01-01T10:00:00Z"}`, 400)
	call("POST", "finish/history/1", `{"watched_at":"yesterday"}`, 400)
	call("POST", "finish/history/1", "", 204)
	if got := call("GET", "progress", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatal(got)
	}
}

func TestAscendingTimeline(t *testing.T) {
	s, st := newModuleServer(t, "music,video")
	const at = 1741390200 // 2025-03-07T23:30:00Z
	if _, err := st.AddListens(context.Background(), 1, []store.ListenInput{
		{Artist: "Artist", Track: "First", ListenedAt: at},
		{Artist: "Artist", Track: "Second", ListenedAt: at},
		{Artist: "Artist", Track: "Third", ListenedAt: at + 100},
	}); err != nil {
		t.Fatal(err)
	}
	diaryRequest(t, s, "POST", "/api/video/history", `[
 {"movie":{"title":"Film"},"watched_at":"2025-03-07T23:30:00Z"},
 {"show":{"title":"Series"},"episode":{"season":1,"number":2},"watched_at":"2025-03-07T23:30:00Z"},
 {"movie":{"title":"Older"},"watched_at":"2024-01-03T02:03:04Z"}]`, "", 201)
	walk := func(params string) string {
		t.Helper()
		var titles []string
		next := ""
		for range 9 {
			var page struct {
				Events []diary.Event
				Next   string
			}
			data := diaryRequest(t, s, "GET", "/api/diary?period=all&limit=1&"+params+"&before="+url.QueryEscape(next), "", "", 200)
			if err := json.Unmarshal([]byte(data), &page); err != nil {
				t.Fatal(err)
			}
			for _, e := range page.Events {
				titles = append(titles, e.Title)
			}
			if next = page.Next; next == "" {
				break
			}
		}
		return strings.Join(titles, ",")
	}
	for params, want := range map[string]string{
		"order=asc":              "Older,First,Second,Film,Series,Third",
		"order=desc":             "Third,Series,Film,Second,First,Older",
		"order=asc&module=video": "Older,Film,Series",
		"order=asc&module=music": "First,Second,Third",
		"kind=track&q=sec":       "Second",
		"kind=movie":             "Film,Older",
		"q=artist":               "Third,Second,First",
	} {
		if got := walk(params); got != want {
			t.Errorf("%s: got %s, want %s", params, got, want)
		}
	}
}
