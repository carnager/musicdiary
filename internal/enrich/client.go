// Package enrich fetches artist and album metadata and artwork from
// MusicBrainz, the Cover Art Archive, Deezer, fanart.tv and Wikipedia.
package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"musicdiary/internal/ratelimit"
)

const UserAgent = "musicdiary/1.0 ( self-hosted scrobble diary )"

var errNotFound = errors.New("not found")

type limiter = ratelimit.Limiter

type client struct {
	http   *http.Client
	mb     *limiter
	deezer *limiter
	fanart *limiter
	wiki   *limiter
}

func newClient() *client {
	return &client{
		http:   &http.Client{Timeout: 30 * time.Second},
		mb:     ratelimit.MusicBrainz,
		deezer: ratelimit.New(150 * time.Millisecond),
		fanart: ratelimit.New(250 * time.Millisecond),
		wiki:   ratelimit.New(200 * time.Millisecond),
	}
}

func (c *client) getJSON(ctx context.Context, lim *limiter, u string, v any) error {
	for attempt := 0; ; attempt++ {
		if err := lim.Wait(ctx); err != nil {
			return err
		}
		req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			return err
		}
		if (resp.StatusCode == 503 || resp.StatusCode == 429) && attempt < 3 {
			resp.Body.Close()
			time.Sleep(time.Duration(2<<attempt) * time.Second)
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode == 404 {
			return errNotFound
		}
		if resp.StatusCode != 200 {
			return fmt.Errorf("%s: HTTP %d", redact(u), resp.StatusCode)
		}
		return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(v)
	}
}

func redact(u string) string {
	if i := strings.Index(u, "api_key="); i >= 0 {
		return u[:i] + "api_key=…"
	}
	return u
}

// download stores an image at dst. It returns errNotFound for 404s.
func (c *client) download(ctx context.Context, lim *limiter, u, dst string) error {
	if lim != nil {
		if err := lim.Wait(ctx); err != nil {
			return err
		}
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", u, nil)
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == 404 {
		return errNotFound
	}
	if resp.StatusCode != 200 {
		return fmt.Errorf("image %s: HTTP %d", redact(u), resp.StatusCode)
	}
	if ct := resp.Header.Get("Content-Type"); ct != "" && !strings.HasPrefix(ct, "image/") && !strings.HasPrefix(ct, "application/octet-stream") {
		return fmt.Errorf("image %s: unexpected content type %s", redact(u), ct)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, 20<<20))
	f.Close()
	if err != nil || n < 100 {
		os.Remove(tmp)
		if err == nil {
			err = errNotFound
		}
		return err
	}
	return os.Rename(tmp, dst)
}

// luceneQuote quotes a value for a MusicBrainz search query.
func luceneQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	return `"` + r.Replace(s) + `"`
}

func q(s string) string { return url.QueryEscape(s) }
