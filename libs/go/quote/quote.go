// Package quote decides whether exact words come from a source.
package quote

import (
	"strings"
	"unicode"
)

// In reports whether the source holds the quote, ignoring spacing, punctuation
// and capitals, which scans often change. Every word must match, in order.
func In(source, quote string) bool {
	q := plain(quote)
	return strings.TrimSpace(q) != "" && strings.Contains(plain(source), q)
}

func plain(s string) string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) })
	return " " + strings.Join(words, " ") + " "
}
