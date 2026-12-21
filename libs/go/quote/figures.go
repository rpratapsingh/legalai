package quote

import (
	"slices"
	"strings"
)

// Figures reports whether every number written in digits in the words also stands
// in one of the texts. A model that gets one digit of a sum wrong is caught here.
func Figures(words string, texts ...string) bool {
	runs := func(s string) []string {
		return strings.FieldsFunc(strings.ReplaceAll(s, ",", ""), func(r rune) bool { return r < '0' || r > '9' })
	}
	var have []string
	for _, t := range texts {
		have = append(have, runs(t)...)
	}
	return !slices.ContainsFunc(runs(words), func(n string) bool { return !slices.Contains(have, n) })
}
