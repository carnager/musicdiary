package store

import "strings"

// StripEdition removes suffixes like "(Deluxe Edition)" or "[Remastered]".
func StripEdition(title string) string {
	t := title
	for {
		i := strings.LastIndexAny(t, "([")
		if i <= 0 || !strings.ContainsAny(t[i:], ")]") {
			return strings.TrimSpace(t)
		}
		inner := strings.ToLower(t[i:])
		hit := false
		for _, w := range []string{"deluxe", "edition", "remaster", "expanded", "anniversary", "bonus", "version", "special", "explicit", "reissue", "disc", "cd"} {
			if strings.Contains(inner, w) {
				hit = true
				break
			}
		}
		if !hit {
			return strings.TrimSpace(t)
		}
		t = strings.TrimSpace(t[:i])
	}
}
