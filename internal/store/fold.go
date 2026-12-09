package store

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

var foldReplacer = strings.NewReplacer("ß", "ss", "æ", "ae", "œ", "oe", "ø", "o", "ł", "l", "đ", "d", "þ", "th", "&", "and", "+", "and")

// Fold reduces a name to lowercase ASCII letters and digits for loose
// matching: "King for a Day... Fool" == "King for a Day, Fool",
// "Mata Leão" == "Mata Leao", "bißchen" == "bisschen", "A & B" == "A and B".
func Fold(s string) string {
	s = foldReplacer.Replace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case unicode.Is(unicode.Mn, r):
			// combining accent: dropped
		}
	}
	return b.String()
}
