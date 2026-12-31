package outside

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// plain writes text one way only, so that a name cannot hide behind letters that look
// the same: no invisible characters, no accents, no wide or decorated letters.
func plain(s string) string {
	return norm.NFC.String(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Mn, r) || r == utf8.RuneError {
			return -1
		}
		return r
	}, norm.NFKD.String(s)))
}

// latin says whether our code can compare a word with the names it knows, which are
// written in Latin letters.
func latin(w string) bool {
	return !strings.ContainsFunc(w, func(r rune) bool {
		return (unicode.IsLetter(r) || unicode.IsMark(r)) && !unicode.Is(unicode.Latin, r)
	})
}

// near says whether a word is a name in another spelling, or holds it: "Mohammad"
// for "Mohammed", "nairpriya" for "Priya". Both are in small letters.
func near(w, name string) bool {
	a, b := []rune(w), []rune(name)
	if len(b) < 5 || len(a) < 5 {
		return w == name
	}
	if strings.Contains(w, name) {
		return true
	}
	most := 1
	if min(len(a), len(b)) >= 6 {
		most = 2
	}
	if max(len(a), len(b))-min(len(a), len(b)) > most {
		return false
	}
	return changes(a, b) <= most
}

// changes counts the letters to add, drop or replace to get from one word to the other.
func changes(a, b []rune) int {
	row := make([]int, len(b)+1)
	for j := range row {
		row[j] = j
	}
	for i := range a {
		corner := row[0]
		row[0] = i + 1
		for j := range b {
			cost := corner
			if a[i] != b[j] {
				cost++
			}
			corner = row[j+1]
			row[j+1] = min(cost, row[j+1]+1, row[j]+1)
		}
	}
	return row[len(b)]
}

// initials are the first letters of a name, when it has two words or more.
func initials(name string) string {
	out := []rune{}
	for _, w := range inName.Split(name, -1) {
		if small := strings.ToLower(w); w != "" && small != "and" && small != "of" && small != "the" && small != "pvt" && small != "private" && small != "ltd" && small != "limited" && small != "llp" {
			first, _ := utf8.DecodeRuneInString(small)
			out = append(out, first)
		}
	}
	if len(out) < 2 {
		return ""
	}
	return string(out)
}

var (
	oneWord  = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+(?:['’]s\b)?`)
	letters  = regexp.MustCompile(`\b\p{L}\b(?:[.\s]+\p{L}\b)+\.?`) // "R. K. I."
	shouting = regexp.MustCompile(`\b\p{Lu}{3,6}\b`)
)

// variants takes out words that are a known name in another spelling, and its initials.
func (of Cleaner) variants(text string) string {
	put := func(re *regexp.Regexp, kind string, is func(string) bool) {
		text = outsideMarks(text, func(s string) string {
			return re.ReplaceAllStringFunc(s, func(w string) string {
				if is(w) {
					return " [" + kind + "] "
				}
				return w
			})
		})
	}
	put(oneWord, OtherScript, func(w string) bool { return !latin(w) })
	put(oneWord, Name, func(w string) bool {
		w = strings.ToLower(strings.NewReplacer("'s", "", "’s", "").Replace(w))
		return !common[w] && !proper[w] && !ordinary[w] && slices.ContainsFunc(of.alone, func(name string) bool { return near(w, name) })
	})
	put(letters, Name, func(w string) bool {
		w = strings.ToLower(inName.ReplaceAllString(w, ""))
		return slices.ContainsFunc(of.initials, func(all string) bool { return strings.Contains(all, w) })
	})
	put(shouting, Name, func(w string) bool { return slices.Contains(of.initials, strings.ToLower(w)) })
	return text
}

var (
	// A list of sections must be announced as one: after "section 138 and" may come an amount.
	oneLaw   = regexp.MustCompile(`(?i)\b(?:section|sec\.?|article|rule|regulation|schedule|chapter|order\s+(?:\d{1,2}|[ivxl]{1,7})\s+rule)\s+` + section + `(?:\s*(?:/|read with|r/w)\s*` + section + `)*`)
	manyLaws = regexp.MustCompile(`(?i)\b(?:sections|secs\.?|articles|rules|regulations|order\s+(?:\d{1,2}|[ivxl]{1,7})\s+rules)\s+` + section + `(?:(?:\s*,\s+(?:and\s+)?|\s*/\s*|\s+(?:and|or|read with|r/w)\s+)` + section + `)*`)
	others   = regexp.MustCompile(`(?i)\b(?:act|code|sanhita|adhiniyam|ordinance|rules|regulations),?\s+(?:of\s+)?(?:18|19|20)\d\d\b|\b\d{1,3}\s+(?:days?|weeks?|months?|years?)\b`)
	lastLaw  = regexp.MustCompile(`(?i)(?:\s*,\s+(?:and\s+)?|\s*/\s*|\s+(?:and|or|read with|r/w)\s+)` + section + `$`)
	// What shows that the number before it is no section but a figure: more digits, a
	// unit, a month, or things that are counted ("420 cheques").
	aFigure = regexp.MustCompile(`(?i)^(?:[\p{L}\p{N}(]|[,.:/-]+\p{N}|\s*/-|\s*(?:` + big + `|rupees?|rs|inr|` + months + `|st|nd|rd|th|per\s?cent|percent|%|` + counted + `)\b)`)
	// "Section 5 may be invoked" is no fifth of May.
	mayBe = regexp.MustCompile(`^\s+may\s+(?:be|not|also|still|only|have|apply|extend|cover|include|bar|attract|lie|the|a|an|it)\b`)
)

// lawsOwn finds the numbers that belong to the law and name nobody.
func lawsOwn(s string) [][]int {
	out := others.FindAllStringIndex(s, -1)
	for _, re := range []*regexp.Regexp{oneLaw, manyLaws} {
		for _, m := range re.FindAllStringIndex(s, -1) {
			for m[1] > m[0] && aFigure.MatchString(s[m[1]:]) && !mayBe.MatchString(s[m[1]:]) {
				last := lastLaw.FindStringIndex(s[m[0]:m[1]])
				if last == nil {
					m[1] = m[0]
					break
				}
				m[1] = m[0] + last[0]
			}
			if m[1] > m[0] {
				out = append(out, m)
			}
		}
	}
	slices.SortFunc(out, func(a, b []int) int { return a[0] - b[0] })
	kept := out[:0]
	for _, m := range out {
		if len(kept) == 0 || m[0] >= kept[len(kept)-1][1] {
			kept = append(kept, m)
		}
	}
	return kept
}
