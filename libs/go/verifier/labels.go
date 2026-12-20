package verifier

import (
	"regexp"
	"strings"
)

var (
	labelAside = regexp.MustCompile(`\s*[(\[]\s*S\d{1,2}(?:\s*(?:,|and)\s*S\d{1,2})*\s*[)\]]`)
	label      = regexp.MustCompile(`\b(?:[Ss]ource\s+)?S\d{1,2}\b`)
)

// WithoutLabels takes out our own labels, such as S1, which mean nothing to a
// lawyer. The rules tell the model not to write them, and it sometimes does. The
// source itself is shown as a link beside the paragraph. Anything that is not a
// label we gave stays as it is.
func WithoutLabels(text string, given map[string]string) string {
	ours := func(s string) bool {
		for _, l := range regexp.MustCompile(`S\d{1,2}`).FindAllString(s, -1) {
			if _, ok := given[l]; !ok {
				return false
			}
		}
		return true
	}
	text = labelAside.ReplaceAllStringFunc(text, func(s string) string {
		if ours(s) {
			return ""
		}
		return s
	})
	var out strings.Builder
	last := 0
	for _, at := range label.FindAllStringIndex(text, -1) {
		if !ours(text[at[0]:at[1]]) {
			continue
		}
		before := strings.TrimRight(text[:at[0]], " \n")
		name := "the source"
		if before == "" || strings.ContainsAny(before[len(before)-1:], ".?!") {
			name = "The source"
		}
		if low := strings.ToLower(before); strings.HasSuffix(low, " the") || low == "the" {
			name = "source"
		}
		out.WriteString(text[last:at[0]] + name)
		last = at[1]
	}
	out.WriteString(text[last:])
	return strings.TrimSpace(out.String())
}
