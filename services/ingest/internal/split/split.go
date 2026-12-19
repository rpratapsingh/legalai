// Package split cuts a document into passages. A passage never crosses a page,
// so a citation always names the right one.
package split

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

type Passage struct {
	Page int
	Text string
}

const target, limit = 900, 1600 // characters

var (
	starts = regexp.MustCompile(`^\s*(?:\d{1,3}(?:\.\d{1,2})*[.)]|\(?[a-z]{1,4}\)|[IVX]{1,5}\.)\s+\S`)
	ends   = regexp.MustCompile(`[.?!।:;]["”’)]*$`)
)

func Page(number int, text string) (out []Passage) {
	var b strings.Builder
	flush := func() {
		if t := strings.TrimSpace(b.String()); t != "" {
			out = append(out, Passage{number, t})
		}
		b.Reset()
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		size := utf8.RuneCountInString(b.String())
		if line == "" {
			if size >= target/2 {
				flush()
			}
			continue
		}
		if size >= target && (starts.MatchString(line) || ends.MatchString(b.String())) || size >= limit {
			flush()
		}
		for utf8.RuneCountInString(line) > limit { // one very long line
			r := []rune(line)
			cut := limit
			for cut > limit/2 && !unicode.IsSpace(r[cut]) {
				cut--
			}
			if b.Len() > 0 {
				flush()
			}
			out = append(out, Passage{number, strings.TrimSpace(string(r[:cut]))})
			line = strings.TrimSpace(string(r[cut:]))
		}
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(line)
	}
	flush()
	// A stray last line reads better with the passage before it.
	if n := len(out); n > 1 && utf8.RuneCountInString(out[n-1].Text) < 80 {
		out[n-2].Text += " " + out[n-1].Text
		out = out[:n-1]
	}
	return out
}
