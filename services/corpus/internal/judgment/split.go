// Package judgment finds the court's own words in a law report and cuts them
// into passages that can be cited.
package judgment

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNoStart means the start of the judgment was not found. Such a file must be
// held back: the pages before it hold a headnote, which is not the court's text.
var ErrNoStart = errors.New("judgment: start of the judgment not found")

type Page struct {
	Number int
	Text   string
}

// Passage is one citable piece. Paragraph is 0 when the judgment has no
// paragraph numbers; it is then cited by page.
type Passage struct {
	Paragraph        int
	PageFrom, PageTo int
	Text             string
}

const target, limit = 900, 1600 // characters

var (
	jurisdiction = regexp.MustCompile(`(?i)\b(?:APPELLATE|ORIGINAL|ADVISORY|INHERENT|EXTRAORDINARY|ADMIRALTY)\s+(?:\w+\s+)?JURISDICTION\b`)
	// Allows for misread letters: "The Judgment o~ the Conrt was delivered by".
	delivered = regexp.MustCompile(`(?i)\b(?:jud\S{3,8}|orders?|opinions?)\W{1,4}(?:and\s+\w+\W+)?\S{1,3}\s+(?:the\s+c\S{3,6}|[^\n]{3,90}?)\s+(?:was|were|is)\s+(?:deliver\S*|given|made|pronounced|passed)(?:\W{0,3}by)?`)
	following = regexp.MustCompile(`(?i)\bthe\s+following\s+(?:judge?ments?|orders?|opinions?)\b[^\n]{0,60}`)
	heading   = regexp.MustCompile(`(?m)^\s*(?:J\s?U\s?D\s?G\s?E?\s?M\s?E\s?N\s?T|O\s?R\s?D\s?E\s?R)\s*$`)
	byline    = regexp.MustCompile(`(?m)^\s*(?:Dr\.?\s*)?[A-Z][A-Z .,'’]{3,45},?\s*(?:C\.?\s*J\.?\s*I?\.?|J\.?\s?J?\.?)\s*(?:[:.\-–—]|$)`)

	// Printed since 2024, just where the court's own words begin.
	official = regexp.MustCompile(`(?m)^\s*Judge?ment\s*/\s*Order\s+of\s+the\s+Supreme\s+Court\s*$`)

	// Headnote points end with marks such as [175G-H; 176A] or [Para 8][1014-G].
	// The court never writes these, so the judgment cannot begin before the last one.
	headnoteMark = regexp.MustCompile(`\[\s*Paras?\s[^\]\n]{1,40}\]\s*\[|\[\s*\d{2,4}\s?[-–]?\s?[A-H]\s?[-–,;][^\]\n)]{1,40}[\])]`)

	marginLetter = regexp.MustCompile(`^\W*[A-Ha-h]?\W*$`)
	reporter     = regexp.MustCompile(`(?i)SUPREME\s+COURT\s+REPORTS|^\W*(?:\d{1,4}\s+)?[\[(]?(?:19|20)\d\d[\])]?\s*(?:supp\S*\s*)?[(\[]?\d{0,2}[)\]]?\s*S\.?\s?C\.?\s?R\.?(?:\s+\d{1,4})*\W*$`)
	running      = regexp.MustCompile(`^\s*(?:\d{1,4}\s+)?[A-Z][A-Z0-9 .,&'’()\-]{2,}\s(?:v|V|vs)\.?\s[^\n]{2,90}(?:\[[^\]\n]*\]|\([^)\n]*J[^)\n]*\))?\s*\d{0,4}\s*$`)
	// The judge's name printed at the top of a page: [KRISHNA MURARI, J.]
	judgeHeader = regexp.MustCompile(`^\W{0,3}[\[(]\s*(?:(?:DR|MRS?|MS|SMT)\.?\s*)?[A-Z][A-Z .'’\-]{2,50},?\s*(?:C\.?\s?J\.?\s?I?|JJ?)\.?,?\s*[\])]\W{0,3}$`)
	pageOnly    = regexp.MustCompile(`^\s*\d{1,4}\s*$`)
	numbered    = regexp.MustCompile(`^\s*(\d{1,3})\s?\.\s+\D`)
	sentenceEnd = regexp.MustCompile(`[.?!]["”’)]*$`)
)

var (
	namesJudge   = regexp.MustCompile(`\[[^\]\[]{2,60}J\.?\s?J?\.?\s?I?\.?\s*\]`)
	ordinaryWord = regexp.MustCompile(`[a-z]{3}`)
)

// printedHeader spots "B.K. NAIK v. COAL INDIA LTD. [SINGH, J.] 1049". A line
// with ordinary words is kept, because it may hold part of the judgment.
func printedHeader(row string) bool {
	return namesJudge.MatchString(row) && !ordinaryWord.MatchString(row)
}

type line struct {
	text string
	page int
}

// start returns where the judgment begins in the joined text.
func start(text string) (int, bool) {
	if m := official.FindStringIndex(text); m != nil {
		return m[1], true
	}
	from, sure := 0, false
	if m := jurisdiction.FindStringIndex(text); m != nil {
		from, sure = m[1], true
	}
	if m := headnoteMark.FindAllStringIndex(text, -1); m != nil {
		from = max(from, m[len(m)-1][1])
	}
	best := -1
	use := func(re *regexp.Regexp) {
		if m := re.FindStringIndex(text[from:]); m != nil && (best < 0 || from+m[1] < best) {
			best = from + m[1]
		}
	}
	use(delivered)
	use(following)
	if sure {
		// A heading or a judge's name also appears inside headnotes, so these
		// count only after the line that ends the headnote.
		use(heading)
		if m := byline.FindStringIndex(text[from:]); m != nil && (best < 0 || from+m[0] < best) {
			best = from + m[0]
		}
	}
	return best, best >= 0
}

// Split returns the passages of the judgment itself.
func Split(pages []Page) ([]Passage, error) {
	var all strings.Builder
	begins := make([]int, len(pages))
	for i, p := range pages {
		begins[i] = all.Len()
		all.WriteString(p.Text)
		all.WriteByte('\n')
	}
	text := all.String()
	at, ok := start(text)
	if !ok {
		return nil, ErrNoStart
	}
	var lines []line
	for i, p := range pages {
		end := begins[i] + len(p.Text)
		if end <= at {
			continue
		}
		body := p.Text[max(0, at-begins[i]):]
		rows := strings.Split(body, "\n")
		for n, row := range rows {
			row = strings.Join(strings.Fields(row), " ")
			edge := n < 14 || n >= len(rows)-3 // margin letters push headers down
			if marginLetter.MatchString(row) || judgeHeader.MatchString(row) || edge && begins[i] >= at && (printedHeader(row) || pageOnly.MatchString(row) || reporter.MatchString(row) || running.MatchString(row)) {
				continue
			}
			lines = append(lines, line{row, p.Number})
		}
	}
	out := group(lines)
	if len(out) == 0 {
		return nil, ErrNoStart
	}
	return out, nil
}

// paragraphs marks the lines that open a numbered paragraph. Numbers must rise
// steadily from the start, so lists and quoted paragraphs are not mistaken.
func paragraphs(lines []line) map[int]int {
	marks, last := map[int]int{}, 0
	for i, l := range lines {
		m := numbered.FindStringSubmatch(l.text)
		if m == nil {
			continue
		}
		if n, _ := strconv.Atoi(m[1]); n == last+1 || last == 0 && n == 2 || last > 2 && n == last+2 {
			marks[i], last = n, n
		}
	}
	if len(marks) < 3 {
		return nil
	}
	return marks
}

func group(lines []line) []Passage {
	marks := paragraphs(lines)
	var out []Passage
	var b strings.Builder
	cur := Passage{}
	flush := func(next int) {
		if t := strings.TrimSpace(b.String()); hasWords(t) {
			cur.Text = t
			out = append(out, cur)
		}
		b.Reset()
		cur = Passage{Paragraph: next}
	}
	for i, l := range lines {
		if n, ok := marks[i]; ok {
			flush(n)
		}
		size := utf8.RuneCountInString(b.String())
		if size >= limit || size >= target && sentenceEnd.MatchString(strings.TrimSpace(b.String())) {
			flush(cur.Paragraph)
		}
		if cur.PageFrom == 0 {
			cur.PageFrom = l.page
		}
		cur.PageTo = l.page
		join(&b, l.text)
	}
	flush(0)
	return out
}

// join adds a line, repairing words split by a hyphen at the line end.
func join(b *strings.Builder, next string) {
	s := b.String()
	first, _ := utf8.DecodeRuneInString(next)
	if strings.HasSuffix(s, "-") && len(s) > 1 && unicode.IsLower(first) {
		if before, _ := utf8.DecodeLastRuneInString(s[:len(s)-1]); unicode.IsLower(before) {
			b.Reset()
			b.WriteString(s[:len(s)-1])
			b.WriteString(next)
			return
		}
	}
	if s != "" {
		b.WriteByte(' ')
	}
	b.WriteString(next)
}

func hasWords(s string) bool {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n >= 20
}
