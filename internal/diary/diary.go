// Package diary defines the interface between built-in diaries and the shared timeline.
package diary

import (
	"context"
	"net/http"
)

type Handler func(http.ResponseWriter, *http.Request, int64)
type Account func(Handler) http.HandlerFunc

type Event struct {
	Module string `json:"module"`
	ID     int64  `json:"id"`
	At     int64  `json:"at"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Detail string `json:"detail,omitempty"` // artist of a track, episode of a show
	Album  string `json:"album,omitempty"`
	Link   string `json:"link,omitempty"`
	Image  string `json:"image,omitempty"`
}

type Query struct {
	Search, Kind     string
	UserID, From, To int64
	Before, BeforeID int64
	Limit            int
	// Ascending reverses the order. Before then means "continue after".
	Ascending bool
}

// Feed returns newest events first (oldest first when Ascending) and totals by kind for the whole interval.
type Feed func(context.Context, Query) ([]Event, map[string]int64, error)
