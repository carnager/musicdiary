package store

import (
	"reflect"
	"testing"
)

func names(cs []Credit) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.Name+"|"+c.Join)
	}
	return out
}

func TestSplitCredit(t *testing.T) {
	known := func(s string) bool { return Key(s) == "earth, wind & fire" }
	cases := map[string][]string{
		"Janelle Monáe feat. Big Boi":           {"Janelle Monáe| feat. ", "Big Boi|"},
		"Janelle Monáe ft. Big Boi & Prince":    {"Janelle Monáe| ft. ", "Big Boi| & ", "Prince|"},
		"Dead Pioneers w/ Stephanie Byrne":      {"Dead Pioneers| w/ ", "Stephanie Byrne|"},
		"A (feat. B, C and D)":                  {"A| feat. ", "B|, ", "C| and ", "D|"},
		"Simon & Garfunkel":                     {"Simon & Garfunkel|"},
		"Daft Punk":                             {"Daft Punk|"},
		"Lil Nas X":                             {"Lil Nas X|"},
		"Somebody featuring Earth, Wind & Fire": {"Somebody| featuring ", "Earth, Wind & Fire|"},
		"Featurette":                            {"Featurette|"},
	}
	for in, want := range cases {
		if got := names(SplitCredit(in, known)); !reflect.DeepEqual(got, want) {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
	if got := names(TitleFeatures("Tightrope - Feat. Big Boi", nil)); !reflect.DeepEqual(got, []string{"Big Boi|"}) {
		t.Errorf("title dash: %q", got)
	}
	if got := names(TitleFeatures("Tightrope (feat. Big Boi)", nil)); !reflect.DeepEqual(got, []string{"Big Boi|"}) {
		t.Errorf("title: %q", got)
	}
}

func TestSimilarTitle(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"Mata Leao", "Mata Leão", true},
		{"A Senile Animal", "(A) Senile Animal", true},
		{"Souled Out (Deluxe)", "Souled Out", true},
		{"Schöne Scheisse", "Angela / Hundsgemein (single)", false},
		{"Grease Mania", "Sound of the Underground", false},
		{"Postdingensirgendwas", "Mariposa", false},
		{"Vs", "Vs.", true},
	} {
		if got := similarTitle(c.a, c.b); got != c.want {
			t.Errorf("%q vs %q: %v", c.a, c.b, got)
		}
	}
}

func TestFold(t *testing.T) {
	for a, b := range map[string]string{
		"King for a Day, Fool for a Lifetime": "King for a Day... Fool for a Lifetime",
		"Ein kleines bißchen Horrorschau":     "Ein kleines bisschen Horrorschau",
		"Mata Leão":                           "Mata Leao",
		"Simon & Garfunkel":                   "Simon and Garfunkel",
	} {
		if Fold(a) != Fold(b) {
			t.Errorf("%q (%s) != %q (%s)", a, Fold(a), b, Fold(b))
		}
	}
}
