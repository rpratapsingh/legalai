package citation

import (
	"regexp"
	"slices"
	"strings"
)

// Act is an Act or code as a text names it.
type Act struct {
	key  string // of a well-known one, however it is written
	name string // of any other, such as "Negotiable Instruments Act"
}

const (
	bigWord   = `[A-Z][\w'’.]*(?:[-/&][\w.]+)*`
	smallWord = `(?:of|and|the|to|from|in|for|on|due|&)`
	actName   = `(` + bigWord + `(?:,?\s+(?:` + bigWord + `|` + smallWord + `|\([A-Z][^()]{0,80}\)))*?\s+(?i:Act|Code|Sanhita|Adhiniyam|Ordinance))\b`
	sections  = `\b(?i:sections?|secs?\.?|ss?\.?|u/ss?\.?|articles?|arts?\.?)\s*\d[\w()]*(?:(?:\s*[,/&]\s*|\s+)(?:(?i:and|or|to|read with|r/w|sections?|secs?\.?|ss?\.?)\s+)?\d[\w()]*)*`
)

var (
	// These are often written without the word Act, or in a form that their first letters do not give.
	known = []struct {
		key string
		re  *regexp.Regexp
	}{
		{"CPC", regexp.MustCompile(`\bC\.?\s?P\.?\s?C\b|(?i:\bCode\s+of\s+Civil\s+Procedure\b|\bCivil\s+Procedure\s+Code\b)`)},
		{"NDPS", regexp.MustCompile(`\bN\.?\s?D\.?\s?P\.?\s?S\b|(?i:\bNarcotic\s+Drugs\s+(?:and|&)\s+Psychotropic\s+Substances\b)`)},
		{"PMLA", regexp.MustCompile(`\bP\.?\s?M\.?\s?L\.?(?:\s?A\b|\s+Act\b)|(?i:\bPrevention\s+of\s+Money[\s-]*Laundering\b)`)},
		{"POCSO", regexp.MustCompile(`\b(?:POCSO|Pocso)\b|(?i:\bProtection\s+of\s+Children\s+from\s+Sexual\s+Offences\b)`)},
		{"UAPA", regexp.MustCompile(`\bU\.?\s?A\.?\s?\(?P\)?\.?(?:\s?A\b|\s+Act\b)|(?i:\bUnlawful\s+Activities\s+\(?Prevention\)?)`)},
		{"IBC", regexp.MustCompile(`\bIBC\b|(?i:\bInsolvency\s+(?:and|&)\s+Bankruptcy\s+Code\b)`)},
		{"SARFAESI", regexp.MustCompile(`(?i:\bSARFAESI\b|\bSecuriti[sz]ation\s+(?:and|&)\s+Reconstruction\s+of\s+Financial\s+Assets\b)`)},
		{"FEMA", regexp.MustCompile(`\bFEMA\b|(?i:\bForeign\s+Exchange\s+Management\s+Act\b)`)},
		{"TADA", regexp.MustCompile(`\bTADA\b|(?i:\bTerrorist\s+(?:and|&)\s+Disruptive\s+Activities\b)`)},
		{"MCOCA", regexp.MustCompile(`\bMCOCA?\b|(?i:\bMaharashtra\s+Control\s+of\s+Organi[sz]ed\s+Crime\b)`)},
		{"DV", regexp.MustCompile(`\b(?:PW)?D\.?\s?V\.?(?:A\b|\s+Act\b)|(?i:\bDomestic\s+Violence\s+Act\b)`)},
		{"SCST", regexp.MustCompile(`\bS\.?C\.?\s*(?:/|&|and)\s*(?:the\s+)?S\.?T\.?\s+(?:\([^()]*\)\s*)?Act\b|(?i:\bScheduled\s+Castes?\s+(?:and|&)\s+(?:the\s+)?Scheduled\s+Tribes?\s+\(\s*Prevention\s+of\s+Atrocities\s*\)|\bAtrocities\s+Act\b)`)},
	}
	anAct = regexp.MustCompile(actName)
	// Beside a section: "section 138 of the Negotiable Instruments Act", "the Arms Act, 1959, section 27".
	actAfter  = regexp.MustCompile(sections + `\s*(?:\([^()]*\)\s*)?,?\s*(?:(?:of|under|in)\s+)?(?:[Tt]he\s+)?` + actName)
	actBefore = regexp.MustCompile(actName + `,?\s*(?:\(?(?:18|19|20)\d\d\)?)?\s*,?\s*\(?` + sections)

	joins   = regexp.MustCompile(`(?i)^(?:of|and|the|to|from|in|for|on|due|under|by|indian)$`)
	between = regexp.MustCompile(`[^\pL\pN]+`)
	dotted  = regexp.MustCompile(`\b([A-Z])\.`)
	letters = regexp.MustCompile(`^[A-Z]{2,7}$`)
	// "the Central Act" and "the old Code" name nothing.
	vague = regexp.MustCompile(`(?i)^(?:central|state|principal|parent|special|general|said|old|new|earlier|amending|amendment|amended|act|code|this|that|such|same)$`)
)

// ActsNamed returns the Acts and codes that a text names. The well-known ones are
// found anywhere, any other only beside a section, where its name has a clear start.
func ActsNamed(text string) (out []Act) {
	add := func(a Act) {
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	for _, at := range codeName.FindAllStringSubmatchIndex(text, -1) {
		if !another.MatchString(text[:at[0]]) {
			add(Act{key: codeOf(at)})
		}
	}
	for _, k := range known {
		if k.re.MatchString(text) {
			add(Act{key: k.key})
		}
	}
	for _, beside := range []*regexp.Regexp{actAfter, actBefore} {
		for _, m := range beside.FindAllStringSubmatch(text, -1) {
			name := dotted.ReplaceAllString(m[1], "$1")
			if words := bare(name); len(words) == 0 || slices.ContainsFunc(words, vague.MatchString) || wellKnown(name) {
				continue
			}
			add(Act{name: name})
		}
	}
	return out
}

func wellKnown(name string) bool {
	at := codeName.FindStringIndex(name)
	if at != nil && !another.MatchString(name[:at[0]]) {
		return true
	}
	return slices.ContainsFunc(known, func(k struct {
		key string
		re  *regexp.Regexp
	}) bool {
		return k.re.MatchString(name)
	})
}

// NamedIn says whether a text names this Act, in full, shortened or by its first
// letters. "The Act" alone names none.
func (a Act) NamedIn(text string) bool {
	if a.key != "" {
		return slices.Contains(ActsNamed(text), a)
	}
	text = dotted.ReplaceAllString(text, "$1")
	parts := between.Split(strings.Trim(a.name, " .,()"), -1)
	if regexp.MustCompile(`(?i)\b` + strings.Join(parts, `[\s,()&/’'-]+`) + `\b`).MatchString(text) {
		return true
	}
	mine := bare(a.name)
	for _, name := range anAct.FindAllString(text, -1) {
		if theirs := bare(name); len(theirs) > 0 && (within(mine, theirs) || shortFor(mine, name) || shortFor(theirs, a.name)) {
			return true
		}
	}
	return false
}

// bare gives the words that tell one Act from another, without "Act" itself. It gives
// none when a small word stands before "Act", as in "arms and the Act".
func bare(name string) (out []string) {
	all := between.Split(strings.Trim(name, " .,()"), -1)
	all = all[:len(all)-1]
	if len(all) == 0 || joins.MatchString(all[len(all)-1]) && !strings.EqualFold(all[len(all)-1], "indian") {
		return nil
	}
	for _, w := range all {
		if w != "" && !joins.MatchString(w) {
			out = append(out, w)
		}
	}
	return out
}

// within says whether the words stand in the longer name in this order, as "Gratuity"
// does in "Payment of Gratuity". A shorter name in a source does not prove a longer one.
func within(words, longer []string) bool {
	for _, w := range longer {
		if len(words) > 0 && strings.EqualFold(w, words[0]) {
			words = words[1:]
		}
	}
	return len(words) == 0
}

// shortFor says whether one word such as "NI" is made of the first letters of a name.
func shortFor(short []string, name string) bool {
	if len(short) != 1 || !letters.MatchString(short[0]) {
		return false
	}
	first := func(words []string) (out string) {
		for _, w := range words {
			if w != "" {
				out += strings.ToUpper(w[:1])
			}
		}
		return out
	}
	return strings.HasPrefix(first(bare(name)), short[0]) || strings.HasPrefix(first(between.Split(name, -1)), short[0])
}
