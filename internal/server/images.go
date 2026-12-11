package server

import (
	"fmt"
	"hash/fnv"
	"html"
	"net/http"
	"os"
	"strings"
	"unicode"
)

func (s *Server) handleImage(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	id, ok := pathID(r)
	if !ok || (kind != "artist" && kind != "album") {
		http.NotFound(w, r)
		return
	}
	actor, _ := s.resolveActor(r)
	pub := s.st.EntityVisiblePublicly(kind, id)
	if actor == nil && !pub {
		apiError(w, 401, "login required")
		return
	}
	variant := ""
	if r.URL.Query().Get("v") == "bg" && kind == "artist" {
		variant = "bg"
	}
	cacheScope := "private"
	if pub {
		cacheScope = "public"
	}
	p := s.enr.ImagePath(kind, id, variant)
	if st, err := os.Stat(p); err == nil && !st.IsDir() {
		// short max-age: covers can be replaced by a metadata refresh;
		// revalidation is cheap thanks to Last-Modified
		w.Header().Set("Cache-Control", cacheScope+", max-age=600, stale-while-revalidate=86400")
		http.ServeFile(w, r, p)
		return
	}
	if variant == "bg" {
		http.NotFound(w, r)
		return
	}
	_, enriched, exists := s.st.Image(kind, id)
	if !exists {
		http.NotFound(w, r)
		return
	}
	if !enriched {
		s.enr.Request(kind, id)
		w.Header().Set("Cache-Control", "no-store")
	} else {
		w.Header().Set("Cache-Control", cacheScope+", max-age=3600")
	}
	var name string
	if kind == "artist" {
		s.st.DB().QueryRow(`SELECT name FROM artists WHERE id=?`, id).Scan(&name)
	} else {
		s.st.DB().QueryRow(`SELECT title FROM albums WHERE id=?`, id).Scan(&name)
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	w.Header().Set("X-Placeholder", "1")
	w.Write([]byte(placeholderSVG(kind, id, name)))
}

func initials(name string) string {
	var out []rune
	for _, f := range strings.Fields(name) {
		for _, r := range f {
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				out = append(out, unicode.ToUpper(r))
				break
			}
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "♪"
	}
	return string(out)
}

func placeholderSVG(kind string, id int64, name string) string {
	h := fnv.New32a()
	fmt.Fprintf(h, "%s%d%s", kind, id, name)
	v := h.Sum32()
	hue := v % 360
	// flat, low-saturation tile with initials; no gradients or decoration
	return fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 300 300"><rect width="300" height="300" fill="hsl(%d,14%%,24%%)"/><text x="150" y="150" dy=".35em" text-anchor="middle" font-family="system-ui,sans-serif" font-size="84" font-weight="600" fill="hsl(%d,10%%,72%%)">%s</text></svg>`,
		hue, hue, html.EscapeString(initials(name)))
}
