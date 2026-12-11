// Package enrich fetches artist and album metadata and artwork from
// MusicBrainz, the Cover Art Archive, Deezer, fanart.tv and Wikipedia.
package enrich

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
		http: &http.Client{
			Timeout: 30 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return errors.New("too many redirects")
				}
				if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
					return errors.New("disallowed redirect scheme")
				}
				return nil
			},
		},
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
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return redactErr(err)
		}
		req.Header.Set("User-Agent", UserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.http.Do(req)
		if err != nil {
			return redactErr(err)
		}
		if (resp.StatusCode == 503 || resp.StatusCode == 429) && attempt < 3 {
			resp.Body.Close()
			select {
			case <-time.After(time.Duration(2<<attempt) * time.Second):
			case <-ctx.Done():
				return ctx.Err()
			}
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

var apiKeyRe = regexp.MustCompile(`(?i)(api_key=)[^&\s"']+`)

func redact(u string) string {
	return apiKeyRe.ReplaceAllString(u, "${1}…")
}

func redactErr(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		cp := *ue
		cp.URL = redact(cp.URL)
		return &cp
	}
	msg := err.Error()
	if red := redact(msg); red != msg {
		return errors.New(red)
	}
	return err
}

func isAllowedImageMIME(ct string) bool {
	switch ct {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return true
	}
	return false
}

// download stores an image at dst. It returns errNotFound for 404s.
func (c *client) download(ctx context.Context, lim *limiter, u, dst string) error {
	pu, err := url.Parse(u)
	if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return fmt.Errorf("image %s: invalid url", redact(u))
	}
	if lim != nil {
		if err := lim.Wait(ctx); err != nil {
			return err
		}
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return redactErr(err)
	}
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		return redactErr(err)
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
	lr := io.LimitReader(resp.Body, 20<<20)
	head := make([]byte, 512)
	hn, herr := io.ReadFull(lr, head)
	if herr != nil && herr != io.EOF && herr != io.ErrUnexpectedEOF {
		return herr
	}
	head = head[:hn]
	if hn < 100 {
		return errNotFound
	}
	if sniff := http.DetectContentType(head); !isAllowedImageMIME(sniff) {
		return fmt.Errorf("image %s: unsupported image content %s", redact(u), sniff)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	tmp := dst + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o640)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.MultiReader(bytes.NewReader(head), lr))
	closeErr := f.Close()
	if err != nil || closeErr != nil || n < 100 {
		os.Remove(tmp)
		if err == nil {
			if closeErr != nil {
				err = closeErr
			} else {
				err = errNotFound
			}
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
