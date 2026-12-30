package verifier

import (
	"regexp"
	"strings"

	"legalai.local/legalai/libs/go/citation"
)

var (
	labelAside = regexp.MustCompile(`\s*[(\[]\s*S\d{1,2}(?:\s*(?:,|and)\s*S\d{1,2})*\s*[)\]]`)
	labelFirst = regexp.MustCompile(`(?m)^\s*S\d{1,2}\s*[:–—-]\s+`) // "S1: 14 March 2024"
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
	drop := func(s string) string {
		if ours(s) {
			return ""
		}
		return s
	}
	text = labelAside.ReplaceAllStringFunc(labelFirst.ReplaceAllStringFunc(text, drop), drop)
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

var (
	sentence = regexp.MustCompile(`[^.!?\n]+(?:[.!?]+(?:\s|$)|\n|$)`)
	// A full stop after these does not end a sentence. Splitting "A v. B" would hide the name.
	short = regexp.MustCompile(`(?i)\b(v|vs|no|nos|mr|mrs|ms|dr|st|ltd|pvt|co|ors|anr|[a-z])\.`)
	// Nor does one inside a word, as in a file name or a sum.
	inside = regexp.MustCompile(`\.([\pL\pN])`)
)

// Note makes a model's working words fit to show. They are not checked against a
// source, so every sentence that names a case or a citation is left out.
func Note(text string, given map[string]string, longest int) string {
	var b strings.Builder
	text = inside.ReplaceAllString(short.ReplaceAllString(WithoutLabels(text, given), "$1\x00"), "\x00$1")
	for _, s := range sentence.FindAllString(text, -1) {
		s = strings.ReplaceAll(s, "\x00", ".")
		if caseName.MatchString(s) || len(citation.Find(s)) > 0 {
			continue
		}
		b.WriteString(s)
	}
	out := []rune(strings.Join(strings.Fields(b.String()), " "))
	if len(out) > longest {
		out = append(out[:longest-1], '…')
	}
	return string(out)
}
