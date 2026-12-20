// Package dates finds dates in documents with plain code, so none is invented
// and the same file always gives the same answer.
package dates

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Found is one date and the sentence around it, both exactly as written.
type Found struct {
	Day      time.Time
	NoYear   bool // "2 February": the year is not stated and is never guessed
	Written  string
	Sentence string
}

// Hindi says whether Devanagari was needed to read the date.
func (f Found) Hindi() bool {
	return strings.IndexFunc(f.Written, func(r rune) bool { return r >= utf8.RuneSelf }) >= 0
}

const months = `(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`

var (
	// OCR often drops the space in "5 June", so none is needed.
	dayFirst   = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?(?:\s+day)?(?:\s+of)?[\s\-]*` + months + `\.?,?[\s\-]*((?:18|19|20)\d{2})?\b`)
	monthFirst = regexp.MustCompile(`(?i)\b` + months + `\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+((?:18|19|20)\d{2})\b`)
	numbers    = regexp.MustCompile(`\b(\d{1,2})[./\-](\d{1,2})[./\-]((?:18|19|20)\d{2}|\d{2})\b`) // day first, as in India
	iso        = regexp.MustCompile(`\b((?:18|19|20)\d{2})-(\d{2})-(\d{2})\b`)

	// These read text that has been through simplify.
	hindiDayFirst   = regexp.MustCompile(`\b(\d{1,2})(?:वीं|वें|ली|ला)?[\s\-]*` + hindiMonths + `(?:[\s,\-]*(?:सन्\s*)?((?:18|19|20)\d{2})\b)?`)
	hindiMonthFirst = regexp.MustCompile(hindiMonths + `\s+(\d{1,2}),?\s+((?:18|19|20)\d{2})\b`)
)

// verb spots "may" and "march" used as ordinary words.
var verb = regexp.MustCompile(`(?:may|march)\W*$`)

func month(s string) int {
	return strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(s)[:3])/3 + 1
}

func number(s string) int { n, _ := strconv.Atoi(s); return n }

// hit is a date's place in simplified text.
type hit struct {
	at, end int
	day     time.Time
	noYear  bool
}

// scan finds the dates in simplified text, in order.
func scan(text string) []hit {
	type raw struct{ at, end, y, m, d int }
	var found []raw
	read := func(re *regexp.Regexp, parts func(g []string) (y, m, d int)) {
		for _, x := range re.FindAllStringSubmatchIndex(text, -1) {
			g := make([]string, len(x)/2)
			for i := range g {
				if x[2*i] >= 0 {
					g[i] = text[x[2*i]:x[2*i+1]]
				}
			}
			y, m, d := parts(g)
			found = append(found, raw{x[0], x[1], y, m, d})
		}
	}
	read(iso, func(g []string) (int, int, int) { return number(g[1]), number(g[2]), number(g[3]) })
	read(dayFirst, func(g []string) (int, int, int) { return number(g[3]), month(g[2]), number(g[1]) })
	read(monthFirst, func(g []string) (int, int, int) { return number(g[3]), month(g[1]), number(g[2]) })
	read(hindiDayFirst, func(g []string) (int, int, int) { return number(g[3]), hindiMonth[g[2]], number(g[1]) })
	read(hindiMonthFirst, func(g []string) (int, int, int) { return number(g[3]), hindiMonth[g[1]], number(g[2]) })
	read(numbers, func(g []string) (int, int, int) {
		y := number(g[3])
		if len(g[3]) == 2 {
			if y += 2000; y > time.Now().Year()+5 {
				y -= 100
			}
		}
		return y, number(g[2]), number(g[1])
	})
	sort.Slice(found, func(i, j int) bool {
		return found[i].at < found[j].at || found[i].at == found[j].at && found[i].end > found[j].end
	})
	var out []hit
	last := 0
	for _, h := range found {
		year := h.y
		if year == 0 && verb.MatchString(text[h.at:h.end]) {
			continue // "Section 14 may apply" is not the 14th of May
		}
		if inWord(text, h.at, h.end) {
			continue // "5 जूनागढ़" is a place, not the 5th of June
		}
		if year == 0 {
			year = 2000 // a leap year, so 29 February is allowed
		}
		day := time.Date(year, time.Month(h.m), h.d, 0, 0, 0, 0, time.UTC)
		if h.at < last || h.m < 1 || h.m > 12 || day.Day() != h.d || day.Month() != time.Month(h.m) {
			continue // overlaps the one before, or there is no such day
		}
		last = h.end
		out = append(out, hit{h.at, h.end, day, h.y == 0})
	}
	return out
}

// Find returns the dates in the order they appear.
func Find(text string) []Found {
	plain, place := simplify(text)
	all := split(text)
	var out []Found
	for _, h := range scan(plain) {
		from, to := place[h.at], place[h.end]
		out = append(out, Found{h.day, h.noYear, strings.Trim(text[from:to], " ,-\n"), all.at(from, to)})
	}
	return out
}

var stop = regexp.MustCompile(`[.?!।]["”’)]*\s+(?:[A-Z(“"]|\d{1,3}\.\s|\p{Devanagari})`)

// sentences knows where the sentences of one text end.
type sentences struct {
	text string
	ends [][2]int // the closing sign, and the space after it
}

func split(text string) sentences {
	s := sentences{text: text}
	for _, m := range stop.FindAllStringIndex(text, -1) {
		if !abbreviation(text[:m[0]]) {
			s.ends = append(s.ends, [2]int{m[0], m[0] + strings.IndexFunc(text[m[0]:m[1]], unicode.IsSpace)})
		}
	}
	return s
}

// around gives the start and end of the sentence a place is in.
func (s sentences) around(from, to int) (a, b int) {
	if i := sort.Search(len(s.ends), func(i int) bool { return s.ends[i][1] > from }); i > 0 {
		a = s.ends[i-1][1]
	}
	if i := sort.Search(len(s.ends), func(i int) bool { return s.ends[i][0] >= to }); i < len(s.ends) {
		return a, s.ends[i][1]
	}
	return a, len(s.text)
}

// at returns the words around a place, cut at sentence ends.
func (s sentences) at(from, to int) string {
	a, b := s.around(from, to)
	words := strings.Join(strings.Fields(s.text[a:b]), " ")
	if utf8.RuneCountInString(words) > 400 { // a page without full stops
		words = strings.Join(strings.Fields(s.text[max(a, from-150):min(b, to+200)]), " ")
		words = strings.ToValidUTF8(words, "")
	}
	return words
}

var short = regexp.MustCompile(`(?i)(?:^|\W)(?:no|nos|rs|mr|mrs|ms|dr|smt|shri|s|ss|v|vs|art|cl|ltd|co|[a-z])$`)

// hindiShort has "डॉ. राव" and "रु. 500", which do not end a sentence.
var hindiShort = regexp.MustCompile(`(?:^|[\s(])(?:डॉ|डा|क्र|सं|रु|प्रा|लि|पं|एड)$`)

func abbreviation(before string) bool {
	return short.MatchString(before[max(0, len(before)-8):]) || hindiShort.MatchString(before[max(0, len(before)-24):])
}
