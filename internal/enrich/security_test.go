package enrich

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactErrScrubsAPIKey(t *testing.T) {
	uerr := &url.Error{
		Op:  "Get",
		URL: "https://webservice.fanart.tv/v3/music/1234?api_key=TOPSECRET123&foo=bar",
		Err: errors.New("connection refused"),
	}
	got := redactErr(uerr).Error()
	if strings.Contains(got, "TOPSECRET123") {
		t.Fatalf("api_key leaked in redacted error: %q", got)
	}
	if !strings.Contains(got, "api_key=…") {
		t.Fatalf("expected redaction marker, got %q", got)
	}
}

func TestSafeHTTPURLAndHostMatches(t *testing.T) {
	if u := safeHTTPURL("javascript:alert(1)//bandcamp.com"); u != "" {
		t.Fatalf("accepted javascript URL: %q", u)
	}
	if hostMatches("javascript:alert(1)//bandcamp.com", "bandcamp.com") {
		t.Fatal("hostMatches matched javascript URL")
	}
	if hostMatches("https://evilbandcamp.com/a", "bandcamp.com") {
		t.Fatal("hostMatches matched lookalike domain")
	}
	if !hostMatches("https://artist.bandcamp.com/album/x", "bandcamp.com") {
		t.Fatal("hostMatches rejected valid subdomain")
	}
}

func TestDownloadRejectsNonRasterImage(t *testing.T) {
	htmlPayload := bytes.Repeat([]byte("<html><script>alert(1)</script></html>"), 5)
	pngHeader := append([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}, bytes.Repeat([]byte{0}, 128)...)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/html":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Write(htmlPayload)
		case "/svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			w.Write(bytes.Repeat([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), 3))
		case "/png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngHeader)
		}
	}))
	defer srv.Close()

	c := newClient()
	dir := t.TempDir()
	if err := c.download(context.Background(), nil, srv.URL+"/html", filepath.Join(dir, "html.jpg")); err == nil {
		t.Fatal("download accepted HTML disguised as image/jpeg")
	}
	if err := c.download(context.Background(), nil, srv.URL+"/svg", filepath.Join(dir, "svg.jpg")); err == nil {
		t.Fatal("download accepted SVG")
	}
	dst := filepath.Join(dir, "ok.jpg")
	if err := c.download(context.Background(), nil, srv.URL+"/png", dst); err != nil {
		t.Fatalf("download rejected valid PNG: %v", err)
	}
	if _, err := os.Stat(dst); err != nil {
		t.Fatalf("expected downloaded file to exist: %v", err)
	}
}
