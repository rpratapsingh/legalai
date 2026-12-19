// Package dates finds dates in documents with plain code, so none is invented
// and the same file always gives the same answer.
package dates

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Found is one date and the sentence around it, both exactly as written.
type Found struct {
	Day      time.Time
	NoYear   bool // "2 February": the year is not stated and is never guessed
	Written  string
	Sentence string
}

const months = `(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`

var (
	// OCR often drops the space in "5 June", so none is needed.
	dayFirst   = regexp.MustCompile(`(?i)\b(\d{1,2})(?:st|nd|rd|th)?(?:\s+day)?(?:\s+of)?[\s\-]*` + months + `\.?,?[\s\-]*((?:18|19|20)\d{2})?\b`)
	monthFirst = regexp.MustCompile(`(?i)\b` + months + `\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+((?:18|19|20)\d{2})\b`)
	numbers    = regexp.MustCompile(`\b(\d{1,2})[./\-](\d{1,2})[./\-]((?:18|19|20)\d{2}|\d{2})\b`) // day first, as in India
	iso        = regexp.MustCompile(`\b((?:18|19|20)\d{2})-(\d{2})-(\d{2})\b`)
)

// verb spots "may" and "march" used as ordinary words.
var verb = regexp.MustCompile(`(?:may|march)\W*$`)

func month(s string) int {
	return strings.Index("janfebmaraprmayjunjulaugsepoctnovdec", strings.ToLower(s)[:3])/3 + 1
}

func number(s string) int { n, _ := strconv.Atoi(s); return n }

// Find returns the dates in the order they appear.
func Find(text string) []Found {
	type hit struct {
		at, end, y, m, d int
	}
	var hits []hit
	scan := func(re *regexp.Regexp, read func(g []string) (y, m, d int)) {
		for _, x := range re.FindAllStringSubmatchIndex(text, -1) {
			g := make([]string, len(x)/2)
			for i := range g {
				if x[2*i] >= 0 {
					g[i] = text[x[2*i]:x[2*i+1]]
				}
			}
			y, m, d := read(g)
			hits = append(hits, hit{x[0], x[1], y, m, d})
		}
	}
	scan(iso, func(g []string) (int, int, int) { return number(g[1]), number(g[2]), number(g[3]) })
	scan(dayFirst, func(g []string) (int, int, int) { return number(g[3]), month(g[2]), number(g[1]) })
	scan(monthFirst, func(g []string) (int, int, int) { return number(g[3]), month(g[1]), number(g[2]) })
	scan(numbers, func(g []string) (int, int, int) {
		y := number(g[3])
		if len(g[3]) == 2 {
			if y += 2000; y > time.Now().Year()+5 {
				y -= 100
			}
		}
		return y, number(g[2]), number(g[1])
	})
	sort.Slice(hits, func(i, j int) bool {
		return hits[i].at < hits[j].at || hits[i].at == hits[j].at && hits[i].end > hits[j].end
	})
	var out []Found
	last := 0
	for _, h := range hits {
		year := h.y
		if year == 0 && verb.MatchString(text[h.at:h.end]) {
			continue // "Section 14 may apply" is not the 14th of May
		}
		if year == 0 {
			year = 2000 // a leap year, so 29 February is allowed
		}
		day := time.Date(year, time.Month(h.m), h.d, 0, 0, 0, 0, time.UTC)
		if h.at < last || h.m < 1 || h.m > 12 || day.Day() != h.d || day.Month() != time.Month(h.m) {
			continue // overlaps the one before, or there is no such day
		}
		last = h.end
		out = append(out, Found{day, h.y == 0, strings.Trim(text[h.at:h.end], " ,-\n"), sentence(text, h.at, h.end)})
	}
	return out
}

var stop = regexp.MustCompile(`[.?!।]["”’)]*\s+(?:[A-Z(“"]|\d{1,3}\.\s|\p{Devanagari})`)

// sentence returns the words around a place, cut at sentence ends.
func sentence(text string, from, to int) string {
	a, b := 0, len(text)
	for _, m := range stop.FindAllStringIndex(text, -1) {
		end := m[0] + strings.IndexFunc(text[m[0]:m[1]], func(r rune) bool { return r == ' ' || r == '\n' || r == '\t' })
		if end <= from && !abbreviation(text[:m[0]]) {
			a = end
		}
		if m[0] >= to && !abbreviation(text[:m[0]]) {
			b = end
			break
		}
	}
	s := strings.Join(strings.Fields(text[a:b]), " ")
	if r := []rune(s); len(r) > 400 { // a page without full stops
		s = strings.Join(strings.Fields(text[max(a, from-150):min(b, to+200)]), " ")
		s = strings.ToValidUTF8(s, "")
	}
	return s
}

var short = regexp.MustCompile(`(?i)(?:^|\W)(?:no|nos|rs|mr|mrs|ms|dr|smt|shri|s|ss|v|vs|art|cl|ltd|co|[a-z])$`)

func abbreviation(before string) bool { return short.MatchString(before[max(0, len(before)-8):]) }
