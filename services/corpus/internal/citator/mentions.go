package citator

import (
	"regexp"
	"strings"
	"time"
	"unicode"

	"legalai.local/legalai/libs/go/citation"
)

// Mention is one case named in a text.
type Mention struct {
	Case        *Case
	Left, Right party
	Key         string // the citation given with it, if any
	Year        int
	Start, End  int
}

var (
	versus   = regexp.MustCompile(`\s(?:[Vv]|[Vv][Ss]|[Vv]ersus)\b\.?\s*`)
	joiners  = words(`and of the & in for by on etc`)
	endsName = regexp.MustCompile(`[;:“”"\]]|\b(?:reported|wherein|where|while|which|this|it|has|had|was|is|that|held|the court|decided|supra|AIR|SCC|SCR|INSC|SCALE)\b|\(\d{4}\)|\[\d{4}\]|\(supra|\(19|\(20|\.\s+[A-Z][a-z]+\s+[a-z]`)
)

// nameBefore walks left from "v." over words that look like a name, but never
// past floor, where the citation before it ends.
func nameBefore(text string, end, floor int) int {
	at, start := end, end
	for at > floor && end-at < 140 {
		i := at
		for i > floor && unicode.IsSpace(rune(text[i-1])) {
			i--
		}
		j := i
		for j > floor && !unicode.IsSpace(rune(text[j-1])) {
			j--
		}
		w := text[j:i]
		if w == "" {
			break
		}
		bare := strings.Trim(w, `.,()'’‘“"[]`)
		lower := strings.ToLower(bare)
		capital := bare != "" && (unicode.IsUpper([]rune(bare)[0]) || unicode.IsDigit([]rune(bare)[0]))
		if strings.ContainsAny(w, ";:“”\"") && start != end {
			break
		}
		if !capital && !joiners[lower] && bare != "" {
			break
		}
		// "In", "See" and "The decision in" come before a name, not in it.
		if notInName[lower] {
			break
		}
		if capital {
			start = j
		}
		at = j
	}
	return start
}

// otherCourt spots "the High Court of Kerala in", so that a High Court's decision
// is not taken for a Supreme Court judgment with a similar name.
var otherCourt = regexp.MustCompile(`(?i)(?:high\s+court|tribunal|privy\s+council|house\s+of\s+lords|court\s+of\s+appeal|full\s+bench|division\s+bench)(?:\s+of\s+(?:the\s+)?\w+(?:\s+(?:and|&)\s+\w+)?(?:\s+high\s+court)?)?\s*,?\s*(?:in|in\s+the\s+case\s+of|in\s+its\s+(?:decision|judge?ment)\s+in)\s+(?:the\s+case\s+of\s+)?$`)

var notInName = words(`in see also case cases decision judgment judgement court bench per cf vide following wherein from under thus therefore however reliance further moreover similarly recently overruled approved distinguished followed justice overruling following distinguishing approving affirming reversing applying relying doubting`)

// Find returns the cases a text names in full: "X v. Y", with or without a
// citation after it. A case must be older than the judgment that names it.
func (r *Register) Find(text string, decided time.Time) []Mention {
	cites := citation.Find(text)
	var out []Mention
	used := map[int]bool{}
	for _, v := range versus.FindAllStringIndex(text, -1) {
		if strings.TrimSpace(text[v[0]:v[1]])[0] == 'V' && initial.MatchString(tail(text, v[0], 4)) {
			continue // "E. V. Chinnaiah": an initial, not "versus"
		}
		floor := 0
		for _, c := range cites {
			if c.End <= v[0] {
				floor = c.End
			}
		}
		start := nameBefore(text, v[0], floor)
		if start == v[0] {
			continue
		}
		m := Mention{Left: split(text[start:v[0]]), Start: start}
		stop := min(len(text), v[1]+110)
		for stop < len(text) && stop > v[1] && text[stop]&0xC0 == 0x80 {
			stop--
		}
		rest := text[v[1]:stop]
		end := len(rest)
		if e := endsName.FindStringIndex(rest); e != nil {
			end = e[0]
		}
		// Only a citation that follows the name directly is the case's own. In new
		// reports the next one on the page often belongs to another footnote.
		nameEnd := v[1] + len(trimAfterName(rest[:end]))
		for i, c := range cites {
			if c.Start >= v[1] && c.Start-nameEnd < 45 && c.Start-v[1] < 170 && !used[i] && !versus.MatchString(text[v[1]:c.Start]) {
				used[i] = true
				m.Key, m.Year = c.Key, year(c.Key)
				end = min(end, c.Start-v[1])
				m.End = c.End
				break
			}
		}
		name := trimAfterName(rest[:end])
		m.Right = split(name)
		if m.End == 0 {
			m.End = v[1] + len(name)
		}
		if len(m.Left) == 0 || len(m.Right) == 0 {
			continue
		}
		if !otherCourt.MatchString(tail(text, start, 130)) {
			r.resolve(&m, decided)
		}
		out = append(out, m)
	}
	for i, c := range cites {
		if !used[i] {
			m := Mention{Key: c.Key, Year: year(c.Key), Start: c.Start, End: c.End}
			if m.Case = r.earlier(c.Key, decided); m.Case != nil {
				out = append(out, m)
			}
		}
	}
	return out
}

var token = regexp.MustCompile(`\S+`)

// trimAfterName stops at the first ordinary lower-case word after the name, or
// where a footnote mark ends it.
func trimAfterName(s string) string {
	end := len(s)
	if x := footnote.FindStringIndex(s); x != nil {
		end = x[0]
	}
	for _, x := range token.FindAllStringIndex(s[:end], -1) {
		bare := strings.Trim(s[x[0]:x[1]], `.,()'’`)
		if bare != "" && unicode.IsLower([]rune(bare)[0]) && !joiners[strings.ToLower(bare)] && !filler[strings.ToLower(bare)] || bare == "the" {
			return strings.TrimSpace(s[:x[0]])
		}
	}
	return strings.TrimSpace(s[:end])
}

// A footnote's mark: "(3)" in old reports, a bare "3" or "Maharashtra3" in new ones.
var footnote = regexp.MustCompile(`\(\s*[\d'’!lI]{1,3}\s*\)|\d{1,3}(?:[\s,.;]|$)`)

func year(key string) int {
	p := strings.Split(key, ":")
	n := 0
	if len(p) > 1 {
		for _, d := range p[1] {
			if d < '0' || d > '9' {
				return 0
			}
			n = n*10 + int(d-'0')
		}
	}
	return n
}

func (r *Register) earlier(key string, decided time.Time) *Case {
	if c := r.byKey[key]; c != nil && !c.Decided.After(decided) {
		return c
	}
	return nil
}

// supremeCourt is false for a citation that names another court.
func supremeCourt(key string) bool {
	p := strings.Split(key, ":")
	return !(p[0] == "HC" || p[0] == "AIR" && len(p) > 2 && p[2] != "SC")
}

func (r *Register) resolve(m *Mention, decided time.Time) {
	from, to := time.Date(1950, 1, 1, 0, 0, 0, 0, time.UTC), decided
	if m.Key != "" {
		if !supremeCourt(m.Key) {
			return
		}
		if m.Case = r.earlier(m.Key, decided); m.Case != nil {
			return
		}
		// A report comes out in the year of the judgment or soon after.
		from = time.Date(m.Year-3, 1, 1, 0, 0, 0, 0, time.UTC)
		if last := time.Date(m.Year, 12, 31, 0, 0, 0, 0, time.UTC); last.Before(to) {
			to = last
		}
	}
	m.Case = r.ByName(m.Left, m.Right, from, to)
}
