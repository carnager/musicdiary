package server

import (
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"fmt"
	"hash/fnv"
	"html"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/gobold"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"

	"musicdiary/internal/store"
)

// ---- fonts -----------------------------------------------------------------

var (
	badgeFontOnce sync.Once
	fontRegular   *opentype.Font
	fontBold      *opentype.Font
)

func loadBadgeFonts() {
	badgeFontOnce.Do(func() {
		fontRegular, _ = opentype.Parse(goregular.TTF)
		fontBold, _ = opentype.Parse(gobold.TTF)
	})
}

func badgeFace(bold bool, size float64) font.Face {
	loadBadgeFonts()
	f := fontRegular
	if bold {
		f = fontBold
	}
	face, _ := opentype.NewFace(f, &opentype.FaceOptions{
		Size:    size,
		DPI:     72,
		Hinting: font.HintingFull,
	})
	return face
}

func measureText(face font.Face, s string) int {
	if face == nil || s == "" {
		return 0
	}
	return font.MeasureString(face, s).Ceil()
}

func truncateText(face font.Face, s string, maxW int) string {
	if maxW <= 0 || s == "" {
		return ""
	}
	if measureText(face, s) <= maxW {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := strings.TrimSpace(string(runes[:mid])) + "…"
		if measureText(face, cand) <= maxW {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return "…"
	}
	return strings.TrimSpace(string(runes[:lo])) + "…"
}

// ---- palette ---------------------------------------------------------------

type badgeTheme struct {
	Name        string
	Transparent bool
	Border      bool
	BG          color.NRGBA
	Surface     color.NRGBA
	Surface2    color.NRGBA
	BorderCol   color.NRGBA
	Text        color.NRGBA
	Text2       color.NRGBA
	Text3       color.NRGBA
	Accent      color.NRGBA
	HasAccent   bool
	Live        color.NRGBA
}

func (t badgeTheme) bgHex() string     { return hexRGBA(t.BG) }
func (t badgeTheme) surfHex() string   { return hexRGBA(t.Surface) }
func (t badgeTheme) surf2Hex() string  { return hexRGBA(t.Surface2) }
func (t badgeTheme) borderHex() string { return hexRGBA(t.BorderCol) }
func (t badgeTheme) textHex() string   { return hexRGBA(t.Text) }
func (t badgeTheme) text2Hex() string  { return hexRGBA(t.Text2) }
func (t badgeTheme) text3Hex() string  { return hexRGBA(t.Text3) }
func (t badgeTheme) accentHex() string { return hexRGBA(t.Accent) }
func (t badgeTheme) liveHex() string   { return hexRGBA(t.Live) }

func hexRGBA(c color.NRGBA) string {
	return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B)
}

func parseHexColor(s string) (color.NRGBA, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "#")
	if len(s) != 6 {
		return color.NRGBA{}, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return color.NRGBA{}, false
	}
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 255}, true
}

func themeFromRequest(r *http.Request) badgeTheme {
	q := r.URL.Query()
	name := strings.ToLower(strings.TrimSpace(q.Get("theme")))
	var t badgeTheme
	switch name {
	case "light":
		t = badgeTheme{
			Name:      "light",
			Border:    true,
			BG:        color.NRGBA{255, 255, 255, 255},
			Surface:   color.NRGBA{243, 239, 233, 255},
			Surface2:  color.NRGBA{231, 225, 216, 255},
			BorderCol: color.NRGBA{224, 218, 208, 255},
			Text:      color.NRGBA{29, 27, 24, 255},
			Text2:     color.NRGBA{95, 91, 85, 255},
			Text3:     color.NRGBA{143, 138, 130, 255},
			Accent:    color.NRGBA{229, 83, 47, 255},
			Live:      color.NRGBA{29, 138, 86, 255},
		}
	case "transparent":
		t = badgeTheme{
			Name:        "transparent",
			Transparent: true,
			Border:      true,
			BG:          color.NRGBA{0, 0, 0, 0},
			Surface:     color.NRGBA{255, 255, 255, 20},
			Surface2:    color.NRGBA{255, 255, 255, 36},
			BorderCol:   color.NRGBA{255, 255, 255, 34},
			Text:        color.NRGBA{236, 234, 230, 255},
			Text2:       color.NRGBA{178, 177, 173, 255},
			Text3:       color.NRGBA{134, 134, 129, 255},
			Accent:      color.NRGBA{255, 111, 78, 255},
			Live:        color.NRGBA{89, 211, 143, 255},
		}
	default:
		t = badgeTheme{
			Name:      "dark",
			Border:    true,
			BG:        color.NRGBA{25, 27, 33, 255},
			Surface:   color.NRGBA{32, 35, 42, 255},
			Surface2:  color.NRGBA{42, 46, 55, 255},
			BorderCol: color.NRGBA{46, 50, 60, 255},
			Text:      color.NRGBA{236, 234, 230, 255},
			Text2:     color.NRGBA{169, 168, 164, 255},
			Text3:     color.NRGBA{124, 124, 119, 255},
			Accent:    color.NRGBA{255, 111, 78, 255},
			Live:      color.NRGBA{89, 211, 143, 255},
		}
	}
	if q.Get("border") == "0" {
		t.Border = false
	}
	if acc, ok := parseHexColor(q.Get("accent")); ok {
		t.Accent = acc
		t.HasAccent = true
	}
	return t
}

// ---- HTTP handler ----------------------------------------------------------

func (s *Server) handleBadge(w http.ResponseWriter, r *http.Request) {
	rawUser := r.PathValue("user")
	if decoded, err := url.PathUnescape(rawUser); err == nil {
		rawUser = decoded
	}
	u, err := s.st.UserByUsername(strings.TrimSpace(rawUser))
	if err != nil || !u.Public {
		http.NotFound(w, r)
		return
	}

	b, ok := parseBadge(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ext, theme, width := b.ext, b.theme, b.width
	ctx, q := r.Context(), r.URL.Query()
	mode := strings.ToLower(strings.TrimSpace(q.Get("mode")))
	limit := min(max(int(qInt(r, "limit", 5)), 1), 10)

	var render func() ([]byte, error)
	switch b.kind {
	case "now-playing":
		render = func() ([]byte, error) { return s.renderNowPlayingBadge(ctx, u, ext, theme, width) }
	case "recent":
		render = func() ([]byte, error) { return s.renderRecentBadge(ctx, u, ext, theme, width, limit) }
	case "top":
		topKind := cmp.Or(strings.ToLower(strings.TrimSpace(q.Get("type"))), "artists")
		if topKind != "artists" && topKind != "albums" && topKind != "tracks" {
			http.Error(w, "type must be artists, albums or tracks", 400)
			return
		}
		period := badgePeriod(q.Get("period"), "7d")
		render = func() ([]byte, error) { return s.renderTopBadge(ctx, u, ext, theme, width, topKind, period, limit) }
	case "stats":
		period := badgePeriod(q.Get("period"), "all")
		render = func() ([]byte, error) { return s.renderStatsBadge(ctx, u, ext, theme, width, period) }
	case "pill":
		mode = cmp.Or(mode, "now")
		period := "7d"
		if mode == "scrobbles" {
			period = "all"
		}
		period = badgePeriod(q.Get("period"), period)
		render = func() ([]byte, error) { return s.renderPillBadge(ctx, u, ext, theme, mode, period) }
	case "collage":
		cols, rows := parseGrid(q.Get("grid"))
		period := badgePeriod(q.Get("period"), "7d")
		size := int64(200)
		if rows <= 2 && cols >= 4 {
			size = 150
		} else if cols >= 5 || rows >= 5 {
			size = 160
		}
		cell := min(max(int(qInt(r, "size", size)), 64), 300)
		render = func() ([]byte, error) {
			return s.renderCollageBadge(ctx, u, ext, period, cols, rows, cell, q.Get("titles") != "0", q.Get("plays") == "1")
		}
	default:
		http.NotFound(w, r)
		return
	}

	key, maxAge, ttl := "", 300, time.Duration(0)
	if b.kind == "now-playing" || b.kind == "recent" || b.kind == "pill" && mode == "now" {
		maxAge, ttl = 30, 15*time.Second
		if np, err := s.st.NowPlaying(ctx, u.ID); err == nil && np != nil {
			key = fmt.Sprintf("np:%d:%d:%s", np.StartedAt, np.TrackID, np.Track)
		}
	}
	s.serveBadge(w, r, u, b, key, maxAge, ttl, render)
}

type badgeSpec struct {
	kind, ext string
	theme     badgeTheme
	width     int
}

// parseBadge reads "kind.ext" from the path and the common options.
func parseBadge(r *http.Request) (badgeSpec, bool) {
	kind, ext, ok := strings.Cut(strings.ToLower(r.PathValue("spec")), ".")
	if ext == "jpeg" {
		ext = "jpg"
	}
	if !ok || kind == "" || ext != "svg" && ext != "png" && !(ext == "jpg" && kind == "collage") {
		return badgeSpec{}, false
	}
	return badgeSpec{kind, ext, themeFromRequest(r), min(max(int(qInt(r, "width", 440)), 300), 640)}, true
}

// serveBadge renders a badge unless the cache has it. key tells apart live
// states that the request and the store version don't show.
func (s *Server) serveBadge(w http.ResponseWriter, r *http.Request, u *store.User, b badgeSpec, key string, maxAge int, ttl time.Duration, render func() ([]byte, error)) {
	ver, now := s.st.Version(), time.Now()
	day := now.In(s.st.UserLocation(u.ID)).Format(time.DateOnly)
	key = fmt.Sprintf("%d:%s.%s?%s@%s|%s", u.ID, b.kind, b.ext, r.URL.RawQuery, day, key)
	s.badgeMu.Lock()
	cb, ok := s.badgeCache[key]
	s.badgeMu.Unlock()
	if !ok || cb.ver != ver || cb.exp != 0 && now.Unix() >= cb.exp {
		body, err := render()
		if err != nil {
			serverError(w, err)
			return
		}
		cb = cachedBadge{ver: ver, body: body}
		if ttl > 0 {
			cb.exp = now.Add(ttl).Unix()
		}
		s.badgeMu.Lock()
		if len(s.badgeCache) > 256 {
			s.badgeCache = map[string]cachedBadge{}
		}
		s.badgeCache[key] = cb
		s.badgeMu.Unlock()
	}
	writeBadgeResponse(w, b.ext, maxAge, cb.body)
}

func writeBadgeResponse(w http.ResponseWriter, ext string, maxAge int, body []byte) {
	w.Header().Set("Cache-Control", fmt.Sprintf("public, max-age=%d, stale-while-revalidate=%d", maxAge, maxAge*4))
	switch ext {
	case "svg":
		w.Header().Set("Content-Type", "image/svg+xml; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src data:; style-src 'unsafe-inline'; sandbox")
	case "png":
		w.Header().Set("Content-Type", "image/png")
	case "jpg":
		w.Header().Set("Content-Type", "image/jpeg")
	}
	w.Write(body)
}

func badgePeriod(raw, def string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "day", "week", "month", "year", "7d", "30d", "90d", "365d", "all":
		return strings.ToLower(strings.TrimSpace(raw))
	default:
		return def
	}
}

func parseGrid(raw string) (cols, rows int) {
	cols, rows = 3, 3
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return cols, rows
	}
	if a, b, ok := strings.Cut(raw, "x"); ok {
		c, err1 := strconv.Atoi(a)
		r, err2 := strconv.Atoi(b)
		if err1 == nil && err2 == nil && c >= 1 && c <= 5 && r >= 1 && r <= 5 {
			return c, r
		}
	}
	return cols, rows
}

// ---- artwork & placeholders ------------------------------------------------

func (s *Server) loadThumb(kind string, id int64, name string, size int) image.Image {
	if id > 0 {
		p := s.enr.ImagePath(kind, id, "")
		if f, err := os.Open(p); err == nil {
			im, _, decErr := image.Decode(f)
			f.Close()
			if decErr == nil && im.Bounds().Dx() > 0 && im.Bounds().Dy() > 0 {
				return resizeSquare(im, size)
			}
		}
	}
	return placeholderImage(kind, id, name, size)
}

func resizeSquare(src image.Image, size int) *image.RGBA { return resizeCover(src, size, size) }

// resizeCover scales the largest centred part of src with the shape of w×h.
func resizeCover(src image.Image, w, h int) *image.RGBA {
	b := src.Bounds()
	cw, ch := b.Dx(), b.Dy()
	if cw*h > ch*w {
		cw = max(1, ch*w/h)
	} else {
		ch = max(1, cw*h/w)
	}
	crop := image.Rect(0, 0, cw, ch).Add(b.Min).Add(image.Pt((b.Dx()-cw)/2, (b.Dy()-ch)/2))
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	xdraw.BiLinear.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	return dst
}

func placeholderHue(kind string, id int64, name string) float64 {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s%d%s", kind, id, name)
	return float64(h.Sum32() % 360)
}

func hslToNRGBA(h, s, l float64) color.NRGBA {
	c := (1 - math.Abs(2*l-1)) * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := l - c/2
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return color.NRGBA{
		R: uint8(math.Round((r + m) * 255)),
		G: uint8(math.Round((g + m) * 255)),
		B: uint8(math.Round((b + m) * 255)),
		A: 255,
	}
}

func placeholderImage(kind string, id int64, name string, size int) *image.RGBA {
	return placeholderArt(kind, id, name, size, size)
}

func placeholderArt(kind string, id int64, name string, w, h int) *image.RGBA {
	hue := placeholderHue(kind, id, name)
	bg := hslToNRGBA(hue, 0.16, 0.24)
	fg := hslToNRGBA(hue, 0.10, 0.72)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRect(dst, dst.Bounds(), bg)
	in := initials(name)
	face := badgeFace(true, math.Max(10, float64(w)*0.32))
	if face != nil {
		defer face.Close()
		tw := measureText(face, in)
		m := face.Metrics()
		asc := m.Ascent.Ceil()
		x := (w - tw) / 2
		y := (h+asc)/2 - 2
		drawTextRaw(dst, face, x, y, in, fg)
	}
	return dst
}

func thumbDataURI(im image.Image) string {
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, im, &jpeg.Options{Quality: 82})
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
}

// ---- PNG drawing primitives ------------------------------------------------

func blendPixel(dst *image.RGBA, x, y int, c color.NRGBA) {
	if c.A == 0 || !image.Pt(x, y).In(dst.Bounds()) {
		return
	}
	off := dst.PixOffset(x, y)
	if c.A == 255 {
		dst.Pix[off+0] = c.R
		dst.Pix[off+1] = c.G
		dst.Pix[off+2] = c.B
		dst.Pix[off+3] = 255
		return
	}
	sa := float64(c.A) / 255.0
	da := float64(dst.Pix[off+3]) / 255.0
	outA := sa + da*(1-sa)
	if outA <= 0 {
		return
	}
	// dst stores premultiplied RGBA
	dr := float64(dst.Pix[off+0])
	dg := float64(dst.Pix[off+1])
	db := float64(dst.Pix[off+2])
	dst.Pix[off+0] = uint8(math.Round(float64(c.R)*sa + dr*(1-sa)))
	dst.Pix[off+1] = uint8(math.Round(float64(c.G)*sa + dg*(1-sa)))
	dst.Pix[off+2] = uint8(math.Round(float64(c.B)*sa + db*(1-sa)))
	dst.Pix[off+3] = uint8(math.Round(outA * 255))
}

func fillRect(dst *image.RGBA, rect image.Rectangle, c color.NRGBA) {
	rect = rect.Intersect(dst.Bounds())
	for y := rect.Min.Y; y < rect.Max.Y; y++ {
		for x := rect.Min.X; x < rect.Max.X; x++ {
			blendPixel(dst, x, y, c)
		}
	}
}

// roundedRectCoverage returns [0..1] coverage for pixel (px, py) inside rect with corner radius r.
func roundedRectCoverage(px, py float64, rect image.Rectangle, r float64) float64 {
	x0, y0 := float64(rect.Min.X), float64(rect.Min.Y)
	x1, y1 := float64(rect.Max.X), float64(rect.Max.Y)
	cx := math.Max(x0+r, math.Min(px+0.5, x1-r))
	cy := math.Max(y0+r, math.Min(py+0.5, y1-r))
	dx := (px + 0.5) - cx
	dy := (py + 0.5) - cy
	dist := math.Hypot(dx, dy) - r
	if dist <= -0.5 {
		return 1
	}
	if dist >= 0.5 {
		return 0
	}
	return 0.5 - dist
}

func fillRoundedRect(dst *image.RGBA, rect image.Rectangle, radius float64, c color.NRGBA) {
	if c.A == 0 {
		return
	}
	clamped := rect.Intersect(dst.Bounds())
	for y := clamped.Min.Y; y < clamped.Max.Y; y++ {
		for x := clamped.Min.X; x < clamped.Max.X; x++ {
			cov := roundedRectCoverage(float64(x), float64(y), rect, radius)
			if cov <= 0 {
				continue
			}
			pc := c
			pc.A = uint8(math.Round(float64(c.A) * cov))
			blendPixel(dst, x, y, pc)
		}
	}
}

func strokeRoundedRect(dst *image.RGBA, rect image.Rectangle, radius float64, c color.NRGBA) {
	if c.A == 0 {
		return
	}
	inner := image.Rect(rect.Min.X+1, rect.Min.Y+1, rect.Max.X-1, rect.Max.Y-1)
	ir := math.Max(0, radius-1)
	clamped := rect.Intersect(dst.Bounds())
	for y := clamped.Min.Y; y < clamped.Max.Y; y++ {
		for x := clamped.Min.X; x < clamped.Max.X; x++ {
			out := roundedRectCoverage(float64(x), float64(y), rect, radius)
			if out <= 0 {
				continue
			}
			in := roundedRectCoverage(float64(x), float64(y), inner, ir)
			cov := out - in
			if cov <= 0 {
				continue
			}
			pc := c
			pc.A = uint8(math.Round(float64(c.A) * cov))
			blendPixel(dst, x, y, pc)
		}
	}
}

func fillCircle(dst *image.RGBA, cx, cy, r float64, c color.NRGBA) {
	rect := image.Rect(int(math.Floor(cx-r-1)), int(math.Floor(cy-r-1)), int(math.Ceil(cx+r+1)), int(math.Ceil(cy+r+1)))
	fillRoundedRect(dst, rect, r, c)
}

func drawThumbClipped(dst *image.RGBA, rect image.Rectangle, radius float64, src image.Image) {
	scaled := resizeCover(src, rect.Dx(), rect.Dy())
	clamped := rect.Intersect(dst.Bounds())
	for y := clamped.Min.Y; y < clamped.Max.Y; y++ {
		for x := clamped.Min.X; x < clamped.Max.X; x++ {
			cov := roundedRectCoverage(float64(x), float64(y), rect, radius)
			if cov <= 0 {
				continue
			}
			sx, sy := x-rect.Min.X, y-rect.Min.Y
			off := scaled.PixOffset(sx, sy)
			pc := color.NRGBA{
				R: scaled.Pix[off+0],
				G: scaled.Pix[off+1],
				B: scaled.Pix[off+2],
				A: uint8(math.Round(255 * cov)),
			}
			blendPixel(dst, x, y, pc)
		}
	}
}

func drawTextRaw(dst *image.RGBA, face font.Face, x, y int, s string, col color.NRGBA) {
	if face == nil || s == "" {
		return
	}
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: face,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(s)
}

func drawText(dst *image.RGBA, face font.Face, x, y int, s string, col color.NRGBA, maxW int) {
	drawTextRaw(dst, face, x, y, truncateText(face, s, maxW), col)
}

func drawTextRight(dst *image.RGBA, face font.Face, rightX, y int, s string, col color.NRGBA) {
	tw := measureText(face, s)
	drawTextRaw(dst, face, rightX-tw, y, s, col)
}

func encodePNG(im image.Image) ([]byte, error) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ---- formatting helpers ----------------------------------------------------

func fmtIntComma(n int64) string {
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var out strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		out.WriteString(s[:rem])
		if len(s) > rem {
			out.WriteByte(',')
		}
	}
	for i := rem; i < len(s); i += 3 {
		if i > rem {
			out.WriteByte(',')
		}
		out.WriteString(s[i : i+3])
	}
	return out.String()
}

func fmtDurShort(sec int64) string {
	if sec < 60 {
		return "0m"
	}
	d := sec / 86400
	h := (sec % 86400) / 3600
	m := (sec % 3600) / 60
	if d > 0 {
		return fmt.Sprintf("%dd %dh", d, h)
	}
	if h > 0 {
		return fmt.Sprintf("%dh %dm", h, m)
	}
	return fmt.Sprintf("%dm", m)
}

func fmtAgoShort(ts int64) string {
	if ts <= 0 {
		return ""
	}
	d := time.Now().Unix() - ts
	switch {
	case d < 60:
		return "just now"
	case d < 3600:
		return fmt.Sprintf("%dm ago", d/60)
	case d < 86400:
		return fmt.Sprintf("%dh ago", d/3600)
	case d < 86400*30:
		return fmt.Sprintf("%dd ago", d/86400)
	default:
		return time.Unix(ts, 0).UTC().Format("2 Jan")
	}
}

func fmtPlays(n int64) string {
	if n == 1 {
		return "1 play"
	}
	return fmtIntComma(n) + " plays"
}

const svgFontFamily = `-apple-system,BlinkMacSystemFont,'Segoe UI',Inter,Roboto,Helvetica,Arial,sans-serif`

func svgCardShell(w, h int, t badgeTheme) string {
	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, w, h, w, h)
	if !t.Transparent {
		fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%d" height="%d" rx="10" fill="%s"`, w-1, h-1, t.bgHex())
		if t.Border {
			fmt.Fprintf(&b, ` stroke="%s"`, t.borderHex())
		}
		b.WriteString(`/>`)
	} else if t.Border {
		fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%d" height="%d" rx="10" fill="none" stroke="%s" stroke-opacity="0.18"/>`, w-1, h-1, t.textHex())
	}
	return b.String()
}

func pngCardCanvas(w, h int, t badgeTheme) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	if !t.Transparent {
		fillRoundedRect(im, im.Bounds(), 10, t.BG)
	}
	if t.Border {
		strokeRoundedRect(im, im.Bounds(), 10, t.BorderCol)
	}
	return im
}

// ---- 1. Now Playing / Last Played -----------------------------------------

type npBadgeData struct {
	Live    bool
	Status  string
	Track   string
	Artist  string
	Album   string
	ArtKind string
	ArtID   int64
	ArtName string
	User    string
	Art     image.Image // its width sets the text offset
}

func (s *Server) getNPBadgeData(ctx context.Context, u *store.User) npBadgeData {
	d := npBadgeData{User: u.Username, Status: "NO LISTENS YET", Track: "Nothing played yet", Artist: "musicdiary"}
	if np, err := s.st.NowPlaying(ctx, u.ID); err == nil && np != nil {
		d.Live = true
		d.Status = "NOW PLAYING"
		d.Track = np.Track
		d.Artist = np.Artist
		d.Album = np.Album
		if np.AlbumID > 0 {
			d.ArtKind, d.ArtID, d.ArtName = "album", np.AlbumID, np.Album
		} else {
			d.ArtKind, d.ArtID, d.ArtName = "artist", np.ArtistID, np.Artist
		}
		return d
	}
	if ls, err := s.st.Listens(ctx, store.ListenQuery{UserID: u.ID, Limit: 1}); err == nil && len(ls) > 0 {
		l := ls[0]
		d.Status = "LAST PLAYED · " + strings.ToUpper(fmtAgoShort(l.ListenedAt))
		d.Track = l.Track
		d.Artist = l.Artist
		d.Album = l.Album
		if l.AlbumID > 0 {
			d.ArtKind, d.ArtID, d.ArtName = "album", l.AlbumID, l.Album
		} else {
			d.ArtKind, d.ArtID, d.ArtName = "artist", l.ArtistID, l.Artist
		}
	}
	return d
}

func (s *Server) renderNowPlayingBadge(ctx context.Context, u *store.User, ext string, t badgeTheme, w int) ([]byte, error) {
	d := s.getNPBadgeData(ctx, u)
	d.Art = s.loadThumb(d.ArtKind, d.ArtID, d.ArtName, 72)
	return drawPlayingBadge(d, ext, t, w)
}

func drawPlayingBadge(d npBadgeData, ext string, t badgeTheme, w int) ([]byte, error) {
	h := 104
	artW, artH := d.Art.Bounds().Dx(), d.Art.Bounds().Dy()

	fBold15 := badgeFace(true, 15)
	fReg13 := badgeFace(false, 13)
	fReg11 := badgeFace(false, 11)
	fBold10 := badgeFace(true, 10)
	defer fBold15.Close()
	defer fReg13.Close()
	defer fReg11.Close()
	defer fBold10.Close()

	tx := 16 + artW + 14
	userLabel := "@" + d.User
	userW := measureText(fReg11, userLabel)
	statusMaxW := w - tx - 16 - userW - 12
	textMaxW := w - tx - 16
	subLine := d.Artist
	if d.Album != "" {
		subLine += " · " + d.Album
	}

	statusCol := t.Text3
	if t.HasAccent {
		statusCol = t.Accent
	} else if d.Live {
		statusCol = t.Live
	}

	if ext == "svg" {
		var b strings.Builder
		b.WriteString(svgCardShell(w, h, t))
		fmt.Fprintf(&b, `<defs><clipPath id="art"><rect x="16" y="16" width="%d" height="%d" rx="7"/></clipPath></defs>`, artW, artH)
		fmt.Fprintf(&b, `<image x="16" y="16" width="%d" height="%d" clip-path="url(#art)" preserveAspectRatio="xMidYMid slice" href="%s"/>`, artW, artH, thumbDataURI(d.Art))
		fmt.Fprintf(&b, `<circle cx="%d" cy="29" r="3.5" fill="%s"/>`, tx+4, hexRGBA(statusCol))
		fmt.Fprintf(&b, `<text x="%d" y="33" font-family="%s" font-size="10" font-weight="700" letter-spacing="0.6" fill="%s">%s</text>`,
			tx+14, svgFontFamily, hexRGBA(statusCol), html.EscapeString(truncateText(fBold10, d.Status, statusMaxW)))
		fmt.Fprintf(&b, `<text x="%d" y="33" text-anchor="end" font-family="%s" font-size="11" fill="%s">%s</text>`,
			w-16, svgFontFamily, t.text3Hex(), html.EscapeString(userLabel))
		fmt.Fprintf(&b, `<text x="%d" y="59" font-family="%s" font-size="15" font-weight="700" fill="%s">%s</text>`,
			tx, svgFontFamily, t.textHex(), html.EscapeString(truncateText(fBold15, d.Track, textMaxW)))
		fmt.Fprintf(&b, `<text x="%d" y="80" font-family="%s" font-size="13" fill="%s">%s</text>`,
			tx, svgFontFamily, t.text2Hex(), html.EscapeString(truncateText(fReg13, subLine, textMaxW)))
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := pngCardCanvas(w, h, t)
	drawThumbClipped(im, image.Rect(16, 16, 16+artW, 16+artH), 7, d.Art)
	fillCircle(im, float64(tx+4), 29, 3.5, statusCol)
	drawText(im, fBold10, tx+14, 33, d.Status, statusCol, statusMaxW)
	drawTextRight(im, fReg11, w-16, 33, userLabel, t.Text3)
	drawText(im, fBold15, tx, 59, d.Track, t.Text, textMaxW)
	drawText(im, fReg13, tx, 80, subLine, t.Text2, textMaxW)
	return encodePNG(im)
}

// ---- 2. Recent Tracks ------------------------------------------------------

type recentRow struct {
	Track   string
	Artist  string
	Time    string
	Live    bool
	ArtKind string
	ArtID   int64
	ArtName string
	Art     image.Image
}

func (s *Server) renderRecentBadge(ctx context.Context, u *store.User, ext string, t badgeTheme, w, limit int) ([]byte, error) {
	rows := make([]recentRow, 0, limit)
	if np, err := s.st.NowPlaying(ctx, u.ID); err == nil && np != nil {
		rr := recentRow{Track: np.Track, Artist: np.Artist, Time: "now", Live: true}
		if np.AlbumID > 0 {
			rr.ArtKind, rr.ArtID, rr.ArtName = "album", np.AlbumID, np.Album
		} else {
			rr.ArtKind, rr.ArtID, rr.ArtName = "artist", np.ArtistID, np.Artist
		}
		rows = append(rows, rr)
	}
	need := limit - len(rows)
	if need > 0 {
		if ls, err := s.st.Listens(ctx, store.ListenQuery{UserID: u.ID, Limit: need}); err == nil {
			for _, l := range ls {
				rr := recentRow{Track: l.Track, Artist: l.Artist, Time: fmtAgoShort(l.ListenedAt)}
				if l.AlbumID > 0 {
					rr.ArtKind, rr.ArtID, rr.ArtName = "album", l.AlbumID, l.Album
				} else {
					rr.ArtKind, rr.ArtID, rr.ArtName = "artist", l.ArtistID, l.Artist
				}
				rows = append(rows, rr)
			}
		}
	}
	for i, rr := range rows {
		rows[i].Art = s.loadThumb(rr.ArtKind, rr.ArtID, rr.ArtName, 32)
	}
	return drawRecentBadge("Recent tracks", "No recent listens", rows, u, ext, t, w)
}

func drawRecentBadge(heading, none string, rows []recentRow, u *store.User, ext string, t badgeTheme, w int) ([]byte, error) {
	rowH := 42
	headH := 42
	h := headH + max(1, len(rows))*rowH + 10

	fHead := badgeFace(true, 13)
	fBold13 := badgeFace(true, 13)
	fReg11 := badgeFace(false, 11)
	defer fHead.Close()
	defer fBold13.Close()
	defer fReg11.Close()

	userLabel := "@" + u.Username
	tx := 16 + 32 + 10

	headingCol, liveCol := t.Text, t.Live
	if t.HasAccent {
		headingCol, liveCol = t.Accent, t.Accent
	}

	if ext == "svg" {
		var b strings.Builder
		b.WriteString(svgCardShell(w, h, t))
		b.WriteString(`<defs>`)
		for i := range rows {
			y := headH + i*rowH + 5
			fmt.Fprintf(&b, `<clipPath id="r%d"><rect x="16" y="%d" width="32" height="32" rx="5"/></clipPath>`, i, y)
		}
		b.WriteString(`</defs>`)
		fmt.Fprintf(&b, `<text x="16" y="27" font-family="%s" font-size="13" font-weight="700" fill="%s">%s</text>`, svgFontFamily, hexRGBA(headingCol), heading)
		fmt.Fprintf(&b, `<text x="%d" y="27" text-anchor="end" font-family="%s" font-size="11" fill="%s">%s</text>`, w-16, svgFontFamily, t.text3Hex(), html.EscapeString(userLabel))
		fmt.Fprintf(&b, `<line x1="16" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-opacity="%s"/>`, headH-1, w-16, headH-1, t.borderHex(), map[bool]string{true: "0.25", false: "1"}[t.Transparent])
		if len(rows) == 0 {
			fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" font-family="%s" font-size="12" fill="%s">%s</text>`, w/2, headH+26, svgFontFamily, t.text3Hex(), none)
		}
		for i, rr := range rows {
			y := headH + i*rowH
			fmt.Fprintf(&b, `<image x="16" y="%d" width="32" height="32" clip-path="url(#r%d)" preserveAspectRatio="xMidYMid slice" href="%s"/>`, y+5, i, thumbDataURI(rr.Art))
			tw := measureText(fReg11, rr.Time)
			maxW := w - tx - 16 - tw - 12
			timeCol := t.text3Hex()
			if rr.Live {
				timeCol = hexRGBA(liveCol)
			}
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="13" font-weight="600" fill="%s">%s</text>`,
				tx, y+19, svgFontFamily, t.textHex(), html.EscapeString(truncateText(fBold13, rr.Track, maxW)))
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="11" fill="%s">%s</text>`,
				tx, y+34, svgFontFamily, t.text2Hex(), html.EscapeString(truncateText(fReg11, rr.Artist, maxW)))
			fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" font-family="%s" font-size="11" font-weight="%s" fill="%s">%s</text>`,
				w-16, y+24, svgFontFamily, map[bool]string{true: "700", false: "400"}[rr.Live], timeCol, html.EscapeString(rr.Time))
		}
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := pngCardCanvas(w, h, t)
	drawText(im, fHead, 16, 27, heading, headingCol, w-120)
	drawTextRight(im, fReg11, w-16, 27, userLabel, t.Text3)
	fillRect(im, image.Rect(16, headH-1, w-16, headH), t.BorderCol)
	if len(rows) == 0 {
		tw := measureText(fReg11, none)
		drawTextRaw(im, fReg11, (w-tw)/2, headH+26, none, t.Text3)
	}
	for i, rr := range rows {
		y := headH + i*rowH
		drawThumbClipped(im, image.Rect(16, y+5, 48, y+37), 5, rr.Art)
		tw := measureText(fReg11, rr.Time)
		maxW := w - tx - 16 - tw - 12
		drawText(im, fBold13, tx, y+19, rr.Track, t.Text, maxW)
		drawText(im, fReg11, tx, y+34, rr.Artist, t.Text2, maxW)
		timeCol := t.Text3
		if rr.Live {
			timeCol = liveCol
		}
		drawTextRight(im, fReg11, w-16, y+24, rr.Time, timeCol)
	}
	return encodePNG(im)
}

// ---- 3. Top Artists / Albums / Tracks -------------------------------------

type topRow struct {
	Label string
	Plays int64
	Art   image.Image
}

func (s *Server) renderTopBadge(ctx context.Context, u *store.User, ext string, t badgeTheme, w int, topKind, period string, limit int) ([]byte, error) {
	rg, err := s.st.ParseRange(u.ID, period, "", "", "")
	if err != nil {
		return nil, err
	}
	tl, err := s.st.Top(ctx, u.ID, topKind, rg, limit, 0)
	if err != nil {
		return nil, err
	}
	rows := make([]topRow, len(tl.Items))
	for i, it := range tl.Items {
		label := it.Name
		if topKind != "artists" && it.Artist != "" {
			label += " — " + it.Artist
		}
		artKind, artID, artName := topItemArt(topKind, it)
		rows[i] = topRow{label, it.Plays, s.loadThumb(artKind, artID, artName, 30)}
	}
	rad := 5
	if topKind == "artists" {
		rad = 15
	}
	return drawTopBadge(fmt.Sprintf("Top %s · %s", topKind, rg.Label), "No listens in this period", rows, rad, u, ext, t, w)
}

func drawTopBadge(title, none string, items []topRow, rad int, u *store.User, ext string, t badgeTheme, w int) ([]byte, error) {
	var maxPlays int64 = 1
	if len(items) > 0 && items[0].Plays > 0 {
		maxPlays = items[0].Plays
	}

	rowH := 44
	headH := 44
	h := headH + max(1, len(items))*rowH + 10

	fHead := badgeFace(true, 13)
	fBold13 := badgeFace(true, 13)
	fReg11 := badgeFace(false, 11)
	defer fHead.Close()
	defer fBold13.Close()
	defer fReg11.Close()

	userLabel := "@" + u.Username
	artX := 38
	tx := artX + 30 + 10
	barW := w - tx - 16

	if ext == "svg" {
		var b strings.Builder
		b.WriteString(svgCardShell(w, h, t))
		b.WriteString(`<defs>`)
		for i := range items {
			y := headH + i*rowH + 6
			fmt.Fprintf(&b, `<clipPath id="t%d"><rect x="%d" y="%d" width="30" height="30" rx="%d"/></clipPath>`, i, artX, y, rad)
		}
		b.WriteString(`</defs>`)
		userW := measureText(fReg11, userLabel)
		fmt.Fprintf(&b, `<text x="16" y="28" font-family="%s" font-size="13" font-weight="700" fill="%s">%s</text>`,
			svgFontFamily, t.textHex(), html.EscapeString(truncateText(fHead, title, w-32-userW-12)))
		fmt.Fprintf(&b, `<text x="%d" y="28" text-anchor="end" font-family="%s" font-size="11" fill="%s">%s</text>`,
			w-16, svgFontFamily, t.text3Hex(), html.EscapeString(userLabel))
		fmt.Fprintf(&b, `<line x1="16" y1="%d" x2="%d" y2="%d" stroke="%s" stroke-opacity="%s"/>`, headH-1, w-16, headH-1, t.borderHex(), map[bool]string{true: "0.25", false: "1"}[t.Transparent])
		if len(items) == 0 {
			fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="middle" font-family="%s" font-size="12" fill="%s">%s</text>`, w/2, headH+26, svgFontFamily, t.text3Hex(), none)
		}
		for i, it := range items {
			y := headH + i*rowH
			fmt.Fprintf(&b, `<text x="24" y="%d" text-anchor="middle" font-family="%s" font-size="11" font-weight="700" fill="%s">%d</text>`,
				y+25, svgFontFamily, t.text3Hex(), i+1)
			fmt.Fprintf(&b, `<image x="%d" y="%d" width="30" height="30" clip-path="url(#t%d)" preserveAspectRatio="xMidYMid slice" href="%s"/>`,
				artX, y+6, i, thumbDataURI(it.Art))
			playsStr := fmtIntComma(it.Plays)
			pw := measureText(fReg11, playsStr)
			maxW := w - tx - 16 - pw - 10
			fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="13" font-weight="600" fill="%s">%s</text>`,
				tx, y+21, svgFontFamily, t.textHex(), html.EscapeString(truncateText(fBold13, it.Label, maxW)))
			fmt.Fprintf(&b, `<text x="%d" y="%d" text-anchor="end" font-family="%s" font-size="11" fill="%s">%s</text>`,
				w-16, y+21, svgFontFamily, t.text2Hex(), html.EscapeString(playsStr))
			fillW := max(4, int(math.Round(float64(barW)*float64(it.Plays)/float64(maxPlays))))
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, tx, y+30, barW, t.surf2Hex())
			fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="4" rx="2" fill="%s"/>`, tx, y+30, fillW, t.accentHex())
		}
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := pngCardCanvas(w, h, t)
	userW := measureText(fReg11, userLabel)
	drawText(im, fHead, 16, 28, title, t.Text, w-32-userW-12)
	drawTextRight(im, fReg11, w-16, 28, userLabel, t.Text3)
	fillRect(im, image.Rect(16, headH-1, w-16, headH), t.BorderCol)
	if len(items) == 0 {
		tw := measureText(fReg11, none)
		drawTextRaw(im, fReg11, (w-tw)/2, headH+26, none, t.Text3)
	}
	for i, it := range items {
		y := headH + i*rowH
		rankStr := strconv.Itoa(i + 1)
		rw := measureText(fReg11, rankStr)
		drawTextRaw(im, fReg11, 24-rw/2, y+25, rankStr, t.Text3)
		drawThumbClipped(im, image.Rect(artX, y+6, artX+30, y+36), float64(rad), it.Art)
		playsStr := fmtIntComma(it.Plays)
		pw := measureText(fReg11, playsStr)
		maxW := w - tx - 16 - pw - 10
		drawText(im, fBold13, tx, y+21, it.Label, t.Text, maxW)
		drawTextRight(im, fReg11, w-16, y+21, playsStr, t.Text2)
		fillW := max(4, int(math.Round(float64(barW)*float64(it.Plays)/float64(maxPlays))))
		fillRoundedRect(im, image.Rect(tx, y+30, tx+barW, y+34), 2, t.Surface2)
		fillRoundedRect(im, image.Rect(tx, y+30, tx+fillW, y+34), 2, t.Accent)
	}
	return encodePNG(im)
}

func topItemArt(kind string, it store.TopItem) (string, int64, string) {
	switch kind {
	case "artists":
		return "artist", it.ID, it.Name
	case "albums":
		return "album", it.ID, it.Name
	default:
		if it.AlbumID > 0 {
			return "album", it.AlbumID, it.Name
		}
		return "artist", it.ArtistID, it.Artist
	}
}

// ---- 4. Stats Summary Card -------------------------------------------------

type badgeCell struct{ k, v string }

func (s *Server) renderStatsBadge(ctx context.Context, u *store.User, ext string, t badgeTheme, w int, period string) ([]byte, error) {
	rg, err := s.st.ParseRange(u.ID, period, "", "", "")
	if err != nil {
		return nil, err
	}
	ov, err := s.st.Overview(ctx, u.ID, rg)
	if err != nil {
		return nil, err
	}
	topA, _ := s.st.Top(ctx, u.ID, "artists", rg, 1, 0)

	cells := []badgeCell{
		{"Scrobbles", fmtIntComma(ov.Current.Listens)},
		{"Listening time", fmtDurShort(ov.Current.Seconds)},
		{"Artists", fmtIntComma(ov.Current.Artists)},
		{"Albums", fmtIntComma(ov.Current.Albums)},
	}
	footer := "musicdiary"
	if topA != nil && len(topA.Items) > 0 {
		footer = fmt.Sprintf("Top artist: %s (%s)", topA.Items[0].Name, fmtPlays(topA.Items[0].Plays))
	}
	return drawStatsBadge(rg.Label, cells, footer, u, ext, t, w)
}

func drawStatsBadge(period string, cells []badgeCell, footer string, u *store.User, ext string, t badgeTheme, w int) ([]byte, error) {
	h := 148
	fBold15 := badgeFace(true, 15)
	fBold18 := badgeFace(true, 18)
	fReg11 := badgeFace(false, 11)
	fBold11 := badgeFace(true, 11)
	defer fBold15.Close()
	defer fBold18.Close()
	defer fReg11.Close()
	defer fBold11.Close()

	colW := (w - 32 - 24) / 4

	if ext == "svg" {
		var b strings.Builder
		b.WriteString(svgCardShell(w, h, t))
		fmt.Fprintf(&b, `<text x="16" y="28" font-family="%s" font-size="14" font-weight="700" fill="%s">@%s</text>`, svgFontFamily, t.textHex(), html.EscapeString(u.Username))
		fmt.Fprintf(&b, `<text x="%d" y="28" text-anchor="end" font-family="%s" font-size="11" font-weight="600" fill="%s">%s</text>`, w-16, svgFontFamily, t.accentHex(), html.EscapeString(period))
		for i, c := range cells {
			x := 16 + i*(colW+8)
			fmt.Fprintf(&b, `<rect x="%d" y="42" width="%d" height="62" rx="7" fill="%s"/>`, x, colW, t.surfHex())
			fmt.Fprintf(&b, `<text x="%d" y="61" font-family="%s" font-size="10.5" fill="%s">%s</text>`, x+10, svgFontFamily, t.text3Hex(), html.EscapeString(c.k))
			valCol := t.textHex()
			if i == 0 {
				valCol = t.accentHex()
			}
			fmt.Fprintf(&b, `<text x="%d" y="88" font-family="%s" font-size="17" font-weight="700" fill="%s">%s</text>`,
				x+10, svgFontFamily, valCol, html.EscapeString(truncateText(fBold18, c.v, colW-20)))
		}
		fmt.Fprintf(&b, `<text x="16" y="131" font-family="%s" font-size="11.5" fill="%s">%s</text>`,
			svgFontFamily, t.text2Hex(), html.EscapeString(truncateText(fReg11, footer, w-32-70)))
		fmt.Fprintf(&b, `<text x="%d" y="131" text-anchor="end" font-family="%s" font-size="11" font-weight="700" fill="%s">musicdiary</text>`, w-16, svgFontFamily, t.text3Hex())
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := pngCardCanvas(w, h, t)
	drawText(im, fBold15, 16, 28, "@"+u.Username, t.Text, w-150)
	drawTextRight(im, fBold11, w-16, 28, period, t.Accent)
	for i, c := range cells {
		x := 16 + i*(colW+8)
		fillRoundedRect(im, image.Rect(x, 42, x+colW, 104), 7, t.Surface)
		drawText(im, fReg11, x+10, 61, c.k, t.Text3, colW-16)
		valCol := t.Text
		if i == 0 {
			valCol = t.Accent
		}
		drawText(im, fBold18, x+10, 88, c.v, valCol, colW-16)
	}
	drawText(im, fReg11, 16, 131, footer, t.Text2, w-32-74)
	drawTextRight(im, fBold11, w-16, 131, "musicdiary", t.Text3)
	return encodePNG(im)
}

// ---- 5. Shields-style Micro Pill -------------------------------------------

func (s *Server) renderPillBadge(ctx context.Context, u *store.User, ext string, t badgeTheme, mode, period string) ([]byte, error) {
	label := "musicdiary"
	value := ""
	live := false

	switch mode {
	case "scrobbles":
		rg, err := s.st.ParseRange(u.ID, period, "", "", "")
		if err != nil {
			return nil, err
		}
		ov, err := s.st.Overview(ctx, u.ID, rg)
		if err != nil {
			return nil, err
		}
		if period == "all" {
			label = "scrobbles"
		} else {
			label = "scrobbles (" + period + ")"
		}
		value = fmtIntComma(ov.Current.Listens)
	case "top-artist", "top-album":
		rg, err := s.st.ParseRange(u.ID, period, "", "", "")
		if err != nil {
			return nil, err
		}
		kind := "artists"
		label = "top artist"
		if mode == "top-album" {
			kind = "albums"
			label = "top album"
		}
		if period != "all" {
			label += " (" + period + ")"
		}
		tl, err := s.st.Top(ctx, u.ID, kind, rg, 1, 0)
		if err != nil {
			return nil, err
		}
		if len(tl.Items) > 0 {
			value = tl.Items[0].Name
			if kind == "albums" && tl.Items[0].Artist != "" {
				value = tl.Items[0].Artist + " – " + tl.Items[0].Name
			}
		} else {
			value = "—"
		}
	default: // "now"
		d := s.getNPBadgeData(ctx, u)
		live = d.Live
		if d.Live {
			label = "now playing"
		} else {
			label = "last played"
		}
		if d.Artist != "" && d.Track != "" && d.Status != "NO LISTENS YET" {
			value = d.Artist + " – " + d.Track
		} else {
			value = "nothing yet"
		}
	}
	return drawPillBadge(label, value, live, ext, t)
}

func drawPillBadge(label, value string, live bool, ext string, t badgeTheme) ([]byte, error) {
	fReg11 := badgeFace(false, 11)
	fBold11 := badgeFace(true, 11)
	defer fReg11.Close()
	defer fBold11.Close()

	value = truncateText(fBold11, value, 260)
	dotPad := 0
	if live {
		dotPad = 12
	}
	leftW := measureText(fReg11, label) + 20 + dotPad
	rightW := measureText(fBold11, value) + 20
	w := leftW + rightW
	h := 28

	leftBG := t.Surface
	leftText := t.Text
	if t.Transparent {
		leftBG = color.NRGBA{25, 27, 33, 235}
		leftText = color.NRGBA{236, 234, 230, 255}
	}
	rightBG := t.Accent
	rightText := color.NRGBA{255, 255, 255, 255}
	if relativeLuminance(rightBG) > 0.6 {
		rightText = color.NRGBA{20, 20, 20, 255}
	}

	if ext == "svg" {
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, w, h, w, h)
		fmt.Fprintf(&b, `<defs><clipPath id="p"><rect width="%d" height="%d" rx="6"/></clipPath></defs>`, w, h)
		b.WriteString(`<g clip-path="url(#p)">`)
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="%s"/>`, leftW, h, hexRGBA(leftBG))
		fmt.Fprintf(&b, `<rect x="%d" width="%d" height="%d" fill="%s"/>`, leftW, rightW, h, hexRGBA(rightBG))
		b.WriteString(`</g>`)
		if live {
			fmt.Fprintf(&b, `<circle cx="13" cy="14" r="3.5" fill="%s"/>`, t.liveHex())
		}
		fmt.Fprintf(&b, `<text x="%d" y="18" font-family="%s" font-size="11" fill="%s">%s</text>`,
			10+dotPad, svgFontFamily, hexRGBA(leftText), html.EscapeString(label))
		fmt.Fprintf(&b, `<text x="%d" y="18" font-family="%s" font-size="11" font-weight="700" fill="%s">%s</text>`,
			leftW+10, svgFontFamily, hexRGBA(rightText), html.EscapeString(value))
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRoundedRect(im, image.Rect(0, 0, w, h), 6, leftBG)
	// Paint right segment clipped to the pill's rounded outline.
	for y := 0; y < h; y++ {
		for x := leftW; x < w; x++ {
			cov := roundedRectCoverage(float64(x), float64(y), image.Rect(0, 0, w, h), 6)
			if cov <= 0 {
				continue
			}
			c := rightBG
			c.A = uint8(math.Round(255 * cov))
			blendPixel(im, x, y, c)
		}
	}
	if live {
		fillCircle(im, 13, 14, 3.5, t.Live)
	}
	drawTextRaw(im, fReg11, 10+dotPad, 18, label, leftText)
	drawTextRaw(im, fBold11, leftW+10, 18, value, rightText)
	return encodePNG(im)
}

func relativeLuminance(c color.NRGBA) float64 {
	return (0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)) / 255.0
}

// ---- 6. Album Collage (PNG / JPG / SVG) ------------------------------------

type collageTile struct {
	Name, Sub string
	Plays     int64
	Art       func(w, h int) image.Image
}

func (s *Server) renderCollageBadge(ctx context.Context, u *store.User, ext, period string, cols, rows, cell int, titles, plays bool) ([]byte, error) {
	rg, err := s.st.ParseRange(u.ID, period, "", "", "")
	if err != nil {
		return nil, err
	}
	count := cols * rows
	tl, err := s.st.Top(ctx, u.ID, "albums", rg, count, 0)
	if err != nil {
		return nil, err
	}
	items := make([]collageTile, len(tl.Items))
	for i, al := range tl.Items {
		items[i] = collageTile{al.Name, al.Artist, al.Plays, func(w, _ int) image.Image { return s.loadThumb("album", al.ID, al.Name, w) }}
	}
	return drawCollage(items, ext, cols, rows, cell, cell, titles, plays)
}

func drawCollage(items []collageTile, ext string, cols, rows, cell, cellH int, titles, plays bool) ([]byte, error) {
	count := cols * rows
	w, h := cols*cell, rows*cellH

	titleSz := math.Max(10, float64(cell)*0.075)
	subSz := math.Max(9, float64(cell)*0.062)
	pad := max(6, int(math.Round(float64(cell)*0.045)))

	fTitle := badgeFace(true, titleSz)
	fSub := badgeFace(false, subSz)
	defer fTitle.Close()
	defer fSub.Close()

	if ext == "svg" {
		var b strings.Builder
		fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" width="%d" height="%d" viewBox="0 0 %d %d">`, w, h, w, h)
		b.WriteString(`<defs><linearGradient id="scrim" x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color="#000" stop-opacity="0"/><stop offset="100%" stop-color="#000" stop-opacity="0.82"/></linearGradient></defs>`)
		fmt.Fprintf(&b, `<rect width="%d" height="%d" fill="#0f1014"/>`, w, h)
		for idx, al := range items {
			if idx >= count {
				break
			}
			cx, cy := (idx%cols)*cell, (idx/cols)*cellH
			thumb := al.Art(cell, cellH)
			fmt.Fprintf(&b, `<image x="%d" y="%d" width="%d" height="%d" preserveAspectRatio="xMidYMid slice" href="%s"/>`, cx, cy, cell, cellH, thumbDataURI(thumb))
			if titles || plays {
				gh := int(math.Round(float64(cell) * 0.44))
				fmt.Fprintf(&b, `<rect x="%d" y="%d" width="%d" height="%d" fill="url(#scrim)"/>`, cx, cy+cellH-gh, cell, gh)
				ty := cy + cellH - pad
				maxW := cell - pad*2
				if plays {
					fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="%.1f" fill="rgba(255,255,255,0.78)">%s</text>`,
						cx+pad, ty, svgFontFamily, subSz, html.EscapeString(fmtPlays(al.Plays)))
					ty -= int(math.Ceil(subSz)) + 3
				}
				if titles {
					fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="%.1f" fill="rgba(255,255,255,0.85)">%s</text>`,
						cx+pad, ty, svgFontFamily, subSz, html.EscapeString(truncateText(fSub, al.Sub, maxW)))
					if al.Sub != "" {
						ty -= int(math.Ceil(subSz)) + 3
					}
					fmt.Fprintf(&b, `<text x="%d" y="%d" font-family="%s" font-size="%.1f" font-weight="700" fill="#ffffff">%s</text>`,
						cx+pad, ty, svgFontFamily, titleSz, html.EscapeString(truncateText(fTitle, al.Name, maxW)))
				}
			}
		}
		b.WriteString(`</svg>`)
		return []byte(b.String()), nil
	}

	im := image.NewRGBA(image.Rect(0, 0, w, h))
	fillRect(im, im.Bounds(), color.NRGBA{15, 16, 20, 255})

	for idx, al := range items {
		if idx >= count {
			break
		}
		cx, cy := (idx%cols)*cell, (idx/cols)*cellH
		thumb := al.Art(cell, cellH)
		draw.Draw(im, image.Rect(cx, cy, cx+cell, cy+cellH), thumb, image.Point{}, draw.Src)
		if titles || plays {
			gh := int(math.Round(float64(cell) * 0.44))
			for dy := 0; dy < gh; dy++ {
				alpha := uint8(math.Round(210 * float64(dy) / float64(max(1, gh-1))))
				sc := color.NRGBA{0, 0, 0, alpha}
				y := cy + cellH - gh + dy
				for x := cx; x < cx+cell; x++ {
					blendPixel(im, x, y, sc)
				}
			}
			ty := cy + cellH - pad
			maxW := cell - pad*2
			if plays {
				drawText(im, fSub, cx+pad, ty, fmtPlays(al.Plays), color.NRGBA{255, 255, 255, 200}, maxW)
				ty -= int(math.Ceil(subSz)) + 3
			}
			if titles {
				drawText(im, fSub, cx+pad, ty, al.Sub, color.NRGBA{255, 255, 255, 220}, maxW)
				if al.Sub != "" {
					ty -= int(math.Ceil(subSz)) + 3
				}
				drawText(im, fTitle, cx+pad, ty, al.Name, color.NRGBA{255, 255, 255, 255}, maxW)
			}
		}
	}

	if ext == "jpg" {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, im, &jpeg.Options{Quality: 88}); err != nil {
			return nil, err
		}
		return buf.Bytes(), nil
	}
	return encodePNG(im)
}
