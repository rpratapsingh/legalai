package citation

import (
	"regexp"
	"sort"
	"strings"
)

var (
	section = regexp.MustCompile(`(?i)\b(?:sections?|secs?|ss?|u/ss?|articles?|arts?)\b\.?\s*(\d{1,3}[A-Z]{0,2}(?:\(\d{1,2}\)|\([a-z]\))*(?:\s*(?:,|and|&|or|read with|r/w)\s*\d{1,3}[A-Z]{0,2}(?:\(\d{1,2}\)|\([a-z]\))*)*)`)
	single  = regexp.MustCompile(`(\d{1,3}[A-Za-z]{0,2})(?:\(|\b)`)
)

// Sections returns the section and article numbers mentioned, so that "s. 138",
// "Section 138" and "u/s 138" match exactly. Sub-sections count as the section.
func Sections(text string) []string {
	seen := map[string]bool{}
	for _, m := range section.FindAllStringSubmatch(text, -1) {
		flat := regexp.MustCompile(`\([^)]*\)`).ReplaceAllString(m[1], " ")
		for _, n := range single.FindAllStringSubmatch(flat, -1) {
			seen[strings.ToUpper(n[1])] = true
		}
	}
	out := make([]string, 0, len(seen))
	for s := range seen {
		out = append(out, s)
	}
	sort.Strings(out)
	return out
}
