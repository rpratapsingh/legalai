package citation

import (
	"regexp"
	"slices"
	"strings"
)

// CodeRef is a section of one of the old or new criminal codes.
type CodeRef struct{ Code, Section string }

const (
	oneSection  = `\d{1,3}(?:-?[A-Za-z]{1,2})?(?:\(\w{1,4}\))*`
	sectionWord = `\b(?:[Ss]ections?|[Ss]ecs?|[Ss][Ss]?|[Uu]/[Ss][Ss]?)\b\.?\s*`
	manySection = oneSection + `(?:\s*(?:,\s*and|,|and|&|or|/|read with|r/w)\s*(?:` + sectionWord + `)?` + oneSection + `)*`
)

var (
	// The short forms are read in capitals only: "ipc" is rare, and "bsa" is a word in other texts.
	codeName = regexp.MustCompile(`\b(?:(I\.?\s?P\.?\s?C\b|(?i:(?:Indian\s+)?Penal\s+Code))|(C[Rr]\.?\s?P\.?\s?C\b|(?i:Code\s+of\s+Criminal\s+Procedure|Criminal\s+Procedure\s+Code))|(IEA\b|(?i:(?:Indian\s+)?Evidence\s+Act))|(BNSS\b|(?i:Bharatiya\s+Nagarik\s+Suraksha\s+Sanhita))|(BNS\b|(?i:Bharatiya\s+Nyaya\s+Sanhita))|(BSA\b|(?i:Bharatiya\s+Sakshya\s+Adhiniyam)))`)
	codes    = []string{"IPC", "CRPC", "IEA", "BNSS", "BNS", "BSA"}

	before = regexp.MustCompile(`(?:` + sectionWord + `(` + manySection + `)\s*,?\s*(?:(?:of|under|in)\s+)?(?:the\s+)?|\b(` + manySection + `)\s+)$`)
	after  = regexp.MustCompile(`^\.?(?:\s*,?\s*\(?(?:18|19|20)\d\d\)?)?\s*,?\s*(?:` + sectionWord + `)?(` + manySection + `)(?:[^\w]|$)`)
	each   = regexp.MustCompile(`(\d{1,3})-?([A-Za-z]{0,2})((?:\(\w{1,4}\))*)`)
	// "3 IPC offences" counts offences, and the Ranbir Penal Code was another law.
	counted = regexp.MustCompile(`^\.?\s+(?:offences?|cases?|charges?|matters?|sections?)\b`)
	another = regexp.MustCompile(`(?i)\bRanbir\s+$`)
)

// codeOf says which code a match of codeName is.
func codeOf(m []int) string {
	for g := range codes {
		if m[2*g+2] >= 0 {
			return codes[g]
		}
	}
	return ""
}

// CodeSections returns the sections of the criminal codes that a text names
// together with their code, in order and once each: "s. 302/34 IPC", "section
// 318(4) of the BNS", "IPC 420". Sub-sections count as the section. A number
// without its code is left out, because it could belong to any Act.
func CodeSections(text string) []CodeRef {
	var out []CodeRef
	from := 0
	names := codeName.FindAllStringSubmatchIndex(text, -1)
	for i, m := range names {
		code := codeOf(m)
		lead := text[from:m[0]]
		from = m[1]
		if another.MatchString(lead) {
			continue
		}
		list := ""
		if b := before.FindStringSubmatch(lead); b != nil && (b[1] != "" || !counted.MatchString(text[m[1]:])) {
			list = b[1] + b[2]
		} else if b == nil {
			end := len(text)
			if i+1 < len(names) {
				end = names[i+1][0]
			}
			if a := after.FindStringSubmatchIndex(text[m[1]:end]); a != nil {
				list = text[m[1]+a[2] : m[1]+a[3]]
				from = m[1] + a[3] // these numbers are this code's, not the next one's
			}
		}
		for _, n := range each.FindAllStringSubmatch(list, -1) {
			letters := strings.ToUpper(n[2])
			if slices.Contains([]string{"ST", "ND", "RD", "TH"}, letters) {
				continue
			}
			if ref := (CodeRef{code, n[1] + letters}); !slices.Contains(out, ref) {
				out = append(out, ref)
			}
		}
	}
	return out
}
