// Package format turns the wording of one lawyer's document into a format others can follow:
// plain code takes out the names, dates, amounts and numbers and leaves gaps. It takes out
// too much rather than too little, and it can still miss a name, so a person reads what is
// left before anything is saved.
package format

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"legalai.local/legalai/libs/go/dates"
)

// Known is a name we are sure of, such as the matter's client, and what its gap says.
type Known struct{ Words, Gap string }

// Taken is what is left, and how many places were turned into gaps.
type Taken struct {
	Text                           string
	Names, Dates, Amounts, Numbers int
	Hindi                          bool // it holds Hindi, which has no capitals to know a name by
}

const (
	name = iota
	date
	amount
	number
	keep // words that look like a name or a number and are neither, such as an Act
)

type span struct {
	from, to, kind int
	gap            string
}

const (
	word = `\p{Lu}[\p{L}\p{M}'’.]*(?:-\p{L}[\p{L}\p{M}'’]*)*`
	// A name in capitals or with capital letters: "Rohan K. Mehta", "KAPOOR & SONS".
	run     = word + `(?:[ \t]+(?:(?:of|&)[ \t]+)?` + word + `)*`
	company = `(?i:private[ \t]+limited|pvt\.?[ \t]*ltd\.?|limited|ltd\.?|llp|inc\.?|corporation|(?:&|and)[ \t]+(?:co|sons|brothers|associates)\.?|enterprises|industries|traders|associates|bank)`
	counted = `(?:one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|hundred|thousand|lakhs?|lacs?|crores?|million|billion|and)`
	money   = `(?:Rs\.?|INR|₹|US\$|USD|EUR|GBP|[$€£]|रु\.?|रुपये)`
	scale   = `(?:[ \t]*(?:lakhs?|lacs?|crores?|thousand|million|billion|लाख|करोड़|हज़ार|हजार))?`
	figure  = `\p{Nd}[\p{Nd},]*(?:\.\p{Nd}+)?`
	month   = `(?:Jan(?:uary)?|Feb(?:ruary)?|Mar(?:ch)?|Apr(?:il)?|May|June?|July?|Aug(?:ust)?|Sept?(?:ember)?|Oct(?:ober)?|Nov(?:ember)?|Dec(?:ember)?)`
	act     = `(?:Act|Code|Rules|Regulations|Sanhita|Adhiniyam|Constitution|Ordinance)`
)

var (
	statute  = regexp.MustCompile(`\b` + act + `\b`)
	enacted  = regexp.MustCompile(`^,?[ \t]+(?:of[ \t]+)?(?:18|19|20)\p{Nd}{2}\b`)
	email    = regexp.MustCompile(`[\p{L}\p{Nd}._%+\-]+@[\p{L}\p{Nd}.\-]+|(?i:https?://|www\.)\S+`)
	phone    = regexp.MustCompile(`\+?\p{Nd}[\p{Nd} \t\-]{8,}\p{Nd}`)
	monthly  = regexp.MustCompile(`(?i)\b(?:january|february|march|april|may|june|july|august|september|october|november|december)\b,?[ \t]+(?:18|19|20)\p{Nd}{2}\b|\b(?:18|19|20)\p{Nd}{2}[ \t]*[-–/][ \t]*(?:(?:18|19|20)\p{Nd}{2}|\p{Nd}{2})\b|\b(?:18|19|20)\p{Nd}{2}\b`)
	sum      = regexp.MustCompile(`(?i)` + money + `[ \t]*[:(\-]?[ \t]*` + figure + scale + `(?:[ \t]*/-)?|` + figure + `(?:[ \t]*/-|[ \t]*(?:%|per[ \t]*cent\b|percent\b)|[ \t]*(?:lakhs?|lacs?|crores?|million|billion|rupees|लाख|करोड़|रुपये)(?:[ \t]+rupees)?)|\b\p{Nd}{1,3}(?:,\p{Nd}{2,3})*,\p{Nd}{3}\b(?:\.\p{Nd}+)?`)
	inWords  = regexp.MustCompile(`(?i)\b(?:rupees|rs\.?|inr)[ \t]+` + counted + `(?:[ \t\-]+` + counted + `)*\b|\b` + counted + `(?:[ \t\-]+` + counted + `)*[ \t]+(?:rupees|per[ \t]*cent|percent)\b|\b` + counted + `(?:[ \t\-]+` + counted + `)*[ \t\-]+(?:thousand|lakhs?|lacs?|crores?|million|billion)\b(?:[ \t\-]+` + counted + `)*\b`)
	titled   = regexp.MustCompile(`\b(?i:mr|mrs|ms|dr|shri|smt|sri|kum|kumari|adv|messrs|justice|prof|s/o|d/o|w/o|c/o|m/s|son of|daughter of|wife of)\b\.?[ \t]+(` + run + `)`)
	person   = regexp.MustCompile(`\b(?i:mr|mrs|ms|dr|shri|smt|sri|kum|kumari|adv)\b\.?[ \t]*$`)
	unruly   = regexp.MustCompile(`\b(?i:mr|mrs|ms|dr|shri|smt|sri|s/o|d/o|w/o|c/o)\b\.?[ \t]+(\p{Ll}{3,}(?:[ \t]+\p{Ll}{3,})?)`)
	hindi    = regexp.MustCompile(`(?:श्रीमती|श्री|सुश्री|कुमारी|डॉ\.?|अधिवक्ता)[ \t.]+([\p{Devanagari}]+(?:[ \t]+[\p{Devanagari}]+)?)`)
	firmly   = regexp.MustCompile(run + `[ \t]*,?[ \t]+` + company + `(?:[ \t]+(?:of[ \t]+)?` + word + `)*`)
	banks    = regexp.MustCompile(`(?:` + word + `[ \t]+)*(?:Bank|BANK)[ \t]+(?:of|OF)[ \t]+` + word)
	limited  = regexp.MustCompile(`\b(?:Limited|LIMITED|Ltd|LTD|LLP)\b`)
	runs     = regexp.MustCompile(run)
	token    = regexp.MustCompile(`[^\s,;:()\[\]“”"]+`)
	days     = regexp.MustCompile(`\b` + month + `\.?[ \t]+\p{Nd}{1,2}(?:st|nd|rd|th)?\b|\b\p{Nd}{1,2}(?:st|nd|rd|th)?[ \t]+(?:of[ \t]+)?` + month + `\b|\b\p{Nd}{1,2}[ \t]*/[ \t]*\p{Nd}{1,2}[ \t]*/[ \t]*\p{Nd}{2,4}\b`)
	pin      = regexp.MustCompile(`\b[1-9]\p{Nd}{2} \p{Nd}{3}\b`)
	aged     = regexp.MustCompile(`(?i)\baged?[ \t]*:?[ \t]*(?:about[ \t]+)?(\p{Nd}{1,3})\b`)
	numbered = regexp.MustCompile(`(?i)(?:(\p{L}+)\.?[ \t]+)?\bnos?\b[.:]*[ \t]*(\p{Nd}[\p{Nd}/\-]*)`)
	listed   = regexp.MustCompile(`^\(?\p{Nd}{1,3}[.)](\p{Lu}\p{Ll})`)
	letters  = regexp.MustCompile(`[\p{L}\p{M}]+`)
	small    = regexp.MustCompile(`^\(?\p{Nd}{1,3}(?:\p{L}{1,2})?(?:[.)\-]\(?\p{Nd}{0,3}\p{L}{0,2}\)?)*$|^\p{Nd}{1,3}-\p{Ll}+$|^\p{Nd}{1,2}(?:st|nd|rd|th)$`)
	roman    = regexp.MustCompile(`^x{0,3}(?:ix|iv|v?i{0,3})$`)
	gapped   = regexp.MustCompile(`\[\[[^\]]+\]\]`)
	doubled  = regexp.MustCompile(`\[{2,}|\]{2,}`)
	boxed    = regexp.MustCompile(`\[*(\[\[[^\[\]]+\]\])\]*`)
	beside   = regexp.MustCompile(`\[\[[^\]]+\]\](?:[ \t,]+\[\[[^\]]+\]\])+`)
)

// Take turns the names, dates, amounts and numbers of these lines into gaps.
func Take(lines []string, known []Known) Taken {
	t := &taker{seen: map[string]bool{}, lower: map[string]bool{}, gaps: map[string]string{}, named: map[string]string{}}
	lines = append([]string{}, lines...)
	for i, l := range lines {
		// Brackets of the document itself must not pass for gaps.
		lines[i] = doubled.ReplaceAllStringFunc(strings.ReplaceAll(l, "\u00a0", " "), func(b string) string { return b[:1] })
		// A name in an e-mail address is written small, and is no ordinary word for that.
		for _, w := range letters.FindAllString(email.ReplaceAllString(lines[i], " "), -1) {
			first, _ := utf8.DecodeRuneInString(w)
			t.seen[strings.ToLower(w)] = true
			if unicode.IsLower(first) {
				t.lower[w] = true
			}
			if unicode.Is(unicode.Devanagari, first) {
				t.out.Hindi = true
			}
		}
	}
	for _, k := range known {
		t.know(k)
	}
	found := make([][]span, len(lines))
	for i, l := range lines { // first every name that shows itself as one
		found[i] = t.look(l)
	}
	for i, l := range lines { // then the same names where they do not
		lines[i] = t.cut(l, t.again(l, found[i]))
	}
	t.out.Text = strings.TrimSpace(strings.Join(lines, "\n"))
	return t.out
}

type taker struct {
	seen    map[string]bool   // every word, in small letters
	lower   map[string]bool   // words the document also writes small, so they are ordinary
	gaps    map[string]string // the gap of a whole name
	named   map[string]string // the gap of each word of a name
	known   []*regexp.Regexp
	certain []string // the gap of each of known
	n       int
	out     Taken
}

// plain says whether a word in small letters says nothing about who is meant.
func plain(w string) bool {
	if utf8.RuneCountInString(w) < 2 || roman.MatchString(w) || common[w] || strings.HasSuffix(w, "s") && common[strings.TrimSuffix(w, "s")] {
		return true
	}
	return ending(w)
}

// ending says whether a word ends like the words of a heading, such as "Termination".
func ending(w string) bool {
	if len(w) >= 7 && !endsAlike[w] {
		for _, end := range []string{"ing", "tion", "sion", "ment", "ness", "ance", "ence", "able", "ible", "sive", "tive", "ility", "ally", "ully", "edly", "ately", "ously"} {
			if strings.HasSuffix(w, end) {
				return true
			}
		}
	}
	return false
}

func (t *taker) ordinary(w string) bool {
	w = strings.ToLower(w)
	return plain(w) || t.lower[w]
}

// know makes one name certain, with each of its words that is not an ordinary one.
func (t *taker) know(k Known) {
	parts := strings.Fields(k.Words)
	if len(parts) == 0 || utf8.RuneCountInString(k.Words) < 3 {
		return
	}
	for i, p := range parts {
		parts[i] = regexp.QuoteMeta(p)
	}
	// A big firm has thousands of people, and nearly none of them is in the document.
	if !slices.ContainsFunc(letters.FindAllString(k.Words, -1), func(w string) bool { return t.seen[strings.ToLower(w)] }) && letters.MatchString(k.Words) {
		return
	}
	t.known = append(t.known, regexp.MustCompile(`(?i)`+strings.Join(parts, `\s+`)))
	t.certain = append(t.certain, k.Gap)
	t.remember(k.Words, k.Gap)
}

func (t *taker) remember(words, gap string) {
	if t.gaps[key(words)] == "" {
		t.gaps[key(words)] = gap
	}
	for _, w := range letters.FindAllString(words, -1) {
		if l := strings.ToLower(w); utf8.RuneCountInString(w) > 2 && !t.ordinary(w) && t.named[l] == "" {
			t.named[l] = gap
		}
	}
}

func key(s string) string { return strings.ToLower(strings.Join(letters.FindAllString(s, -1), " ")) }

// gap gives the same name the same gap wherever it stands. "Mehta" after "Rohan Mehta" is
// the same name, and "Suresh Mehta" is another.
func (t *taker) gap(words, kind string) string {
	if g := t.gaps[key(words)]; g != "" {
		return g
	}
	if all := letters.FindAllString(words, -1); len(all) == 1 && t.named[strings.ToLower(all[0])] != "" {
		return t.named[strings.ToLower(all[0])]
	}
	t.n++
	g := fmt.Sprintf("[[%s %d]]", kind, t.n)
	t.remember(words, g)
	return g
}

// look finds what shows itself on one line. Whatever is found first keeps its place.
func (t *taker) look(line string) (out []span) {
	add := func(from, to, kind int, gap string) {
		if from < to && free(out, from, to) {
			out = append(out, span{from, to, kind, gap})
		}
	}
	each := func(re *regexp.Regexp, kind int, gap string) {
		for _, m := range re.FindAllStringIndex(line, -1) {
			add(m[0], m[1], kind, gap)
		}
	}
	for i, re := range t.known {
		for _, m := range re.FindAllStringIndex(line, -1) {
			if whole(line, m[0], m[1]) {
				add(m[0], m[1], name, t.certain[i])
			}
		}
	}
	each(email, number, "[[e-mail or web address]]")
	for _, m := range statute.FindAllStringIndex(line, -1) {
		add(before(line, m[0]), after(line, m[1]), keep, "")
	}
	at := 0
	for _, d := range dates.Find(line) {
		if i := strings.Index(line[at:], d.Written); i >= 0 && d.Written != "" {
			add(at+i, at+i+len(d.Written), date, "[[date]]")
			at += i + len(d.Written)
		}
	}
	each(days, date, "[[date]]")
	each(sum, amount, "[[amount]]")
	each(inWords, amount, "[[amount in words]]")
	for _, m := range numbered.FindAllStringSubmatchIndex(line, -1) {
		if m[2] < 0 || !counts[strings.ToLower(line[m[2]:m[3]])] {
			add(m[4], m[5], number, "[[number]]")
		}
	}
	for _, m := range aged.FindAllStringSubmatchIndex(line, -1) {
		add(m[2], m[3], number, "[[number]]")
	}
	numbers := func(lettered bool) {
		for _, m := range token.FindAllStringIndex(line, -1) {
			if l := listed.FindStringSubmatchIndex(line[m[0]:m[1]]); l != nil { // "1.Sunil" is the first point
				m[0] += l[2]
			}
			if w := strings.TrimRight(line[m[0]:m[1]], ".।"); reference(w) && (letters.MatchString(w) || strings.Contains(w, "/")) == lettered {
				add(m[0], m[0]+len(w), number, "[[number]]")
			}
		}
	}
	numbers(true) // before the years, since "MA/2026/17" holds one
	each(monthly, date, "[[date]]")
	each(phone, number, "[[number]]")
	each(pin, number, "[[number]]")
	numbers(false)
	called := func(from, to int, kind string) {
		if from < to && free(out, from, to) && letters.MatchString(line[from:to]) {
			add(from, to, name, t.gap(line[from:to], kind))
		}
	}
	// A run can touch what was found before, as in "KAVITA DESAI AND MR. [Ramesh Patil]".
	// Each piece that is left is looked at by itself.
	pieces := func(from, to int, fn func(from, to int)) {
		for at := from; at < to; {
			end, next := to, to
			for _, s := range out {
				if s.to > at && s.from < end {
					end, next = max(s.from, at), s.to
				}
			}
			if at < end {
				fn(at, end)
			}
			at = max(next, end)
		}
	}
	for _, re := range []*regexp.Regexp{titled, unruly, hindi} {
		for _, m := range re.FindAllStringSubmatchIndex(line, -1) {
			pieces(m[2], m[3], func(a, b int) {
				from, to := t.inner(line, a, b, true)
				if first := letters.FindStringIndex(line[a:b]); from == to && re == titled && a == m[2] && first != nil && person.MatchString(line[:a]) {
					from, to = a+first[0], a+first[1] // "Mr. Long" is a name, whatever the word
				}
				called(from, to, "name")
			})
		}
	}
	for _, m := range banks.FindAllStringIndex(line, -1) {
		called(m[0], m[1], "name")
	}
	for _, m := range firmly.FindAllStringSubmatchIndex(line, -1) {
		from, to := t.inner(line, m[0], m[1], true)
		if from == to && limited.MatchString(line[m[0]:m[1]]) { // "National Insurance Company Limited"
			from, to = m[0], m[1]
		}
		if from < to { // the words that make it a company go too
			pieces(from, m[1], func(a, b int) { called(a, b, "name") })
		}
	}
	for _, m := range runs.FindAllStringIndex(line, -1) {
		pieces(m[0], m[1], func(a, b int) {
			from, to := t.inner(line, a, b, false)
			called(from, to, "name or place")
		})
	}
	return out
}

// before says where the name of an Act begins that has the word "Act" at this place. A
// person's name in front of it, as in "Mehta relies on the Contract Act", is no part of it.
func before(line string, at int) int {
	parts := token.FindAllStringIndex(line[:at], -1)
	for i := len(parts) - 1; i >= 0; i-- {
		if !statutes[strings.ToLower(strings.Trim(line[parts[i][0]:parts[i][1]], ".'’"))] {
			break
		}
		at = parts[i][0]
	}
	return at
}

// after says where the name of an Act ends that has the word "Act" before this place, with
// "of Civil Procedure" and the year. "The Rules of Sunrise Society" are no such name.
func after(line string, at int) int {
	end, of := at, false
	for i, p := range token.FindAllStringIndex(line[at:], -1) {
		w := strings.ToLower(strings.Trim(line[at+p[0]:at+p[1]], ".'’"))
		if i == 0 && w != "of" || strings.ContainsAny(line[end:at+p[0]], ",;:") || !statutes[w] && w != "of" && w != "and" {
			break
		}
		if of = w == "of" || w == "and"; !of {
			end = at + p[1]
		}
	}
	if y := enacted.FindStringIndex(line[end:]); y != nil {
		end += y[1]
	}
	return end
}

// inner cuts ordinary words off both ends of a run of capitals. Nothing is left when all
// of them are ordinary. sure is for a run that something else shows to be a name, so words
// the document also writes small count too.
func (t *taker) inner(line string, from, to int, sure bool) (int, int) {
	parts := letters.FindAllStringIndex(line[from:to], -1)
	a, b, unusual := -1, -1, false
	for i, p := range parts {
		w := strings.ToLower(line[from+p[0] : from+p[1]])
		if plain(w) && (!sure || !ending(w) || common[w]) {
			continue
		}
		if a < 0 {
			a = i
		}
		b = i
		unusual = unusual || !t.lower[w]
	}
	if a < 0 || !unusual && !sure {
		return 0, 0
	}
	for a > 0 && parts[a-1][1]-parts[a-1][0] == 1 { // an initial goes with the name
		a--
	}
	return from + parts[a][0], from + parts[b][1]
}

// again adds the words of a name that stand alone, in capitals or small.
func (t *taker) again(line string, found []span) []span {
	for _, m := range letters.FindAllStringIndex(line, -1) {
		w := line[m[0]:m[1]]
		if g := t.named[strings.ToLower(w)]; g != "" && !t.ordinary(w) && free(found, m[0], m[1]) {
			found = append(found, span{m[0], m[1], name, g})
		}
	}
	return found
}

func (t *taker) cut(line string, all []span) string {
	var b strings.Builder
	at := 0
	for {
		next := span{from: len(line) + 1}
		for _, s := range all {
			if s.from >= at && s.from < next.from {
				next = s
			}
		}
		if next.from > len(line) {
			break
		}
		b.WriteString(line[at:next.from])
		at = next.to
		if next.kind == keep {
			b.WriteString(line[next.from:next.to])
			continue
		}
		b.WriteString(next.gap)
		switch next.kind {
		case name:
			t.out.Names++
		case date:
			t.out.Dates++
		case amount:
			t.out.Amounts++
		case number:
			t.out.Numbers++
		}
	}
	b.WriteString(line[at:])
	// "[[name 1]] [[name 1]]" is one name that was written in two pieces.
	// "[2024]" becomes one gap, and not one with a third bracket around it.
	return beside.ReplaceAllStringFunc(boxed.ReplaceAllString(b.String(), "$1"), func(s string) string {
		gaps := gapped.FindAllString(s, -1)
		for _, g := range gaps {
			if g != gaps[0] {
				return s
			}
		}
		return gaps[0]
	})
}

// reference says whether a word with figures points at something, such as a case number,
// a PIN code or an account. Clause and section numbers and short counts do not.
func reference(w string) bool {
	digits := 0
	for _, r := range w {
		if unicode.IsDigit(r) {
			digits++
		}
	}
	return digits > 0 && !small.MatchString(w) && (digits >= 4 || strings.ContainsAny(w, `/\-`) || letters.MatchString(w))
}

func free(all []span, from, to int) bool {
	for _, s := range all {
		if from < s.to && s.from < to {
			return false
		}
	}
	return true
}

// whole says whether the match begins and ends where words do.
func whole(line string, from, to int) bool {
	left, _ := utf8.DecodeLastRuneInString(line[:from])
	right, _ := utf8.DecodeRuneInString(line[to:])
	return !wordly(left) && !wordly(right)
}

func wordly(r rune) bool { return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) }
