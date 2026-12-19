package split

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNothingIsLostAndNothingIsTooLong(t *testing.T) {
	var lines []string
	for i := range 120 {
		lines = append(lines, fmt.Sprintf("%d. Word%d is here and the sentence goes on for a little while longer.", i+1, i))
	}
	for name, text := range map[string]string{
		"clauses": strings.Join(lines, "\n"), "one line": strings.Join(lines, " "), "no spaces": strings.Repeat("x", 5000),
		"hindi": strings.Repeat("अपील स्वीकार की जाती है। ", 200), "short": "Only this.", "blank": "\n  \n",
	} {
		got := Page(4, text)
		var all []string
		for _, p := range got {
			if n := utf8.RuneCountInString(p.Text); n > limit+target+100 || p.Page != 4 || !utf8.ValidString(p.Text) {
				t.Errorf("%s: a passage of %d characters on page %d", name, n, p.Page)
			}
			all = append(all, p.Text)
		}
		squash := func(s string) string { return strings.Join(strings.Fields(s), "") }
		if squash(strings.Join(all, " ")) != squash(text) {
			t.Errorf("%s: text was lost or added", name)
		}
	}
}
