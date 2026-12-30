// Package lookup turns what a person types in Search into patterns for ILIKE.
package lookup

import (
	"strings"
	"unicode/utf8"
)

const (
	mostWords   = 8
	mostLetters = 200
)

var plain = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Patterns gives one pattern for each word, to be found anywhere in a name. ok is
// false for something too short or too long to look for.
func Patterns(typed string) (out []string, ok bool) {
	typed = strings.TrimSpace(typed)
	if n := utf8.RuneCountInString(typed); n < 2 || n > mostLetters || strings.ContainsRune(typed, 0) {
		return nil, false
	}
	for _, w := range strings.Fields(typed) {
		if len(out) == mostWords {
			break
		}
		out = append(out, "%"+plain.Replace(w)+"%")
	}
	return out, true
}
