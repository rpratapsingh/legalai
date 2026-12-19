// Package citation finds Indian legal citations in text and writes each one in a
// single standard form, so different spellings of one citation match.
package citation

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Citation is one reference found in text. Key is the standard form.
type Citation struct {
	Key        string
	Start, End int // byte offsets in the text
}

// Go's regular expressions run in linear time, so hostile text cannot hang them.
const (
	year = `((?:18|19|20)\d{2})`
	sp   = `[\s.]*`
)

type rule struct {
	re  *regexp.Regexp
	key func(g []string) string
}

func num(s string) string {
	n, err := strconv.Atoi(s)
	if err != nil {
		return s
	}
	return strconv.Itoa(n)
}

var scrSupp = `(?:supp(?:l|lementary)?` + sp + `(?:\(?(\d{1,2})\)?)?` + sp + `)`

var rules = []rule{
	// 1989 INSC 88
	{regexp.MustCompile(`(?i)\b` + year + `\s*INSC\s*(\d{1,5})\b`), func(g []string) string { return "INSC:" + g[1] + ":" + num(g[2]) }},
	// 2023:DHC:1234, 2023:DHC:1234-DB
	{regexp.MustCompile(`\b` + year + `:([A-Z]{2,6}(?:-[A-Z]{2,4})?):(\d{1,6})(-[A-Z]{2})?\b`), func(g []string) string { return "HC:" + g[1] + ":" + g[2] + ":" + num(g[3]) + g[4] }},
	// (2017) 10 SCC 1
	{regexp.MustCompile(`(?i)[(\[]?\b` + year + `[)\]]?\s*\(?(\d{1,2})\)?\s*S` + sp + `C` + sp + `C\b\.?\s*(\d{1,4})\b`), func(g []string) string { return "SCC:" + g[1] + ":" + num(g[2]) + ":" + num(g[3]) }},
	// 1992 Supp (1) SCC 335
	{regexp.MustCompile(`(?i)[(\[]?\b` + year + `[)\]]?\s*` + scrSupp + `S` + sp + `C` + sp + `C\b\.?\s*(\d{1,4})\b`), func(g []string) string { return "SCC:" + g[1] + ":S" + num(g[2]) + ":" + num(g[3]) }},
	// AIR 1973 SC 1461, A.I.R. 1973 S.C. 1461, AIR 1960 Bom 123
	{regexp.MustCompile(`(?i)\bA` + sp + `I` + sp + `R\b\.?\s*[(\[]?` + year + `[)\]]?\s*(S` + sp + `C|[A-Z][a-z&]{1,9}|[A-Z]{2,5})\b\.?\s*(\d{1,5})\b`), func(g []string) string {
		return "AIR:" + g[1] + ":" + strings.ToUpper(strings.NewReplacer(".", "", " ", "", "\n", "").Replace(g[2])) + ":" + num(g[3])
	}},
	// [1989] 1 S.C.R. 1000, (1989) 1 SCR 1000
	{regexp.MustCompile(`(?i)[(\[]?\b` + year + `[)\]]?\s*\(?(\d{1,2})\)?\s*S` + sp + `C` + sp + `R\b\.?\s*(\d{1,4})\b`), func(g []string) string { return "SCR:" + g[1] + ":" + num(g[2]) + ":" + num(g[3]) }},
	// [1973] Supp. S.C.R. 1
	{regexp.MustCompile(`(?i)[(\[]?\b` + year + `[)\]]?\s*` + scrSupp + `S` + sp + `C` + sp + `R\b\.?\s*(\d{1,4})\b`), func(g []string) string { return "SCR:" + g[1] + ":S" + num(g[2]) + ":" + num(g[3]) }},
	// [1951] S.C.R. 525: early volumes have no number
	{regexp.MustCompile(`(?i)[(\[]\s*` + year + `\s*[)\]]\s*S` + sp + `C` + sp + `R\b\.?\s*(\d{1,4})\b`), func(g []string) string { return "SCR:" + g[1] + ":0:" + num(g[2]) }},
	// 2001 (3) SCALE 45, (2001) 3 SCALE 45
	{regexp.MustCompile(`(?i)[(\[]?\b` + year + `[)\]]?\s*\(?(\d{1,2})\)?\s*SCALE\s*(\d{1,4})\b`), func(g []string) string { return "SCALE:" + g[1] + ":" + num(g[2]) + ":" + num(g[3]) }},
}

// Find returns every citation in order of appearance.
func Find(text string) []Citation {
	var out []Citation
	for _, r := range rules {
		for _, m := range r.re.FindAllStringSubmatchIndex(text, -1) {
			g := make([]string, len(m)/2)
			for i := range g {
				if m[2*i] >= 0 {
					g[i] = text[m[2*i]:m[2*i+1]]
				}
			}
			out = append(out, Citation{r.key(g), m[0], m[1]})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Start < out[j].Start || out[i].Start == out[j].Start && out[i].End > out[j].End
	})
	kept := out[:0]
	for _, c := range out {
		if len(kept) == 0 || c.Start >= kept[len(kept)-1].End {
			kept = append(kept, c)
		}
	}
	return kept
}

// Key returns the standard form when text is exactly one citation.
func Key(text string) (string, error) {
	text = strings.TrimSpace(text)
	if c := Find(text); len(c) == 1 && c[0].Start == 0 && strings.Trim(text[c[0].End:], " .") == "" {
		return c[0].Key, nil
	}
	return "", fmt.Errorf("citation: not a single known citation: %q", text)
}
