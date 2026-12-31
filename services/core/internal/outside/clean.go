// Package outside decides which words may leave the firm for a search on the
// internet, and keeps the log of every one that was sent or held back.
//
// Nothing here trusts a model or a page. Words are cleaned by our code, and what a
// lawyer approved is sent only when cleaning it again changes nothing.
package outside

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What was taken out. The log shows it in its place, such as "[name]".
const (
	Name      = "name"
	Amount    = "amount"
	Date      = "date"
	Number    = "number"
	FromFiles = "words from the files"
	// Our names are in Latin letters, so a word in others cannot be compared with them.
	OtherScript = "words in another script"
)

const (
	mostWords = 16
	mostRunes = 160
	fewest    = 2 // words that must be left, or there is nothing to search for
)

// Cleaned is a search after our code went over it.
type Cleaned struct {
	Words  string   // what may be sent
	Marked string   // the same, with what was taken out named in its place
	Taken  []string // the kinds of things taken out
}

// Enough says whether anything worth searching for is left.
func (c Cleaned) Enough() bool { return len(strings.Fields(c.Words)) >= fewest }

const (
	months  = `(?:jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	digits  = `\p{Nd}[\p{Nd}.,]*`
	ones    = `(?:one|two|three|four|five|six|seven|eight|nine|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen|eighteen|nineteen|twenty|thirty|forty|fifty|sixty|seventy|eighty|ninety|half|quarter|a)`
	first   = `(?:(?:twenty|thirty)[\s-]+)?(?:first|second|third|fourth|fifth|sixth|seventh|eighth|ninth|tenth|eleventh|twelfth|thirteenth|fourteenth|fifteenth|sixteenth|seventeenth|eighteenth|nineteenth|twentieth|thirtieth)`
	big     = `(?:hundred|thousand|lakhs?|lacs?|crores?|karod|hazaa?r|millions?|billions?)`
	counted = `(?:cheques?|units?|shares?|bags?|boxes|cartons|pieces|pcs|sets|items|goods|machines?|looms?|vehicles?|trucks?|cars|flats?|plots?|shops?|rooms|houses|acres?|hectares?|bighas?|kathas?|cents|guntas?|yards|metres?|meters?|feet|km|kms|kilometres?|kg|kgs|grams?|gms|tonnes?|tons?|litres?|quintals?|workers|workmen|employees|persons|people|tenants|buyers|investors|instalments|installments|invoices|bills|receipts|times)`
	section = `\d{1,3}[A-Za-z]{0,3}(?:\(\w{1,4}\))*`
)

var (
	takes = []struct {
		kind string
		re   *regexp.Regexp
	}{
		{Name, regexp.MustCompile(`(?i)\S*@\S*|\bhttps?\S+|\bwww\.\S+`)},
		{Amount, regexp.MustCompile(`(?i)(?:\brs\b\.?|\binr\b|\busd\b|₹|\$|€|£)\s*` + digits + `(?:\s*(?:/-|` + big + `))*(?:\s*rupees)?`)},
		{Amount, regexp.MustCompile(`(?i)` + digits + `\s*(?:` + big + `\b\s*)+(?:rupees\b)?|` + digits + `\s*(?:rupees\b|/-)`)},
		{Amount, regexp.MustCompile(`(?i)\b(?:` + ones + `[\s-]+)*(?:` + ones + `[\s-]+` + big + `\b(?:\s+(?:and\s+)?)?)+(?:(?:` + ones + `[\s-]*)*\b)?(?:rupees\b)?|\b(?:` + ones + `[\s-]+)+rupees\b`)},
		// Any word before a lakh or a crore says how many, in whatever language.
		{Amount, regexp.MustCompile(`(?i)(?:\b\p{L}+\s+)?\b` + big + `\b(?:\s+(?:rupees?|rupaye)\b)?`)},
		{Date, regexp.MustCompile(`(?i)\b(?:` + first + `|(?:` + ones + `[\s-]+)+)\s*(?:day\s+)?(?:of\s+)?` + months + `\b|\b` + months + `\s+(?:of\s+)?(?:last|this|next)\s+year\b`)},
		{Number, regexp.MustCompile(`(?i)\b(?:(?:zero|double|triple|one|two|three|four|five|six|seven|eight|nine)[\s-]+){2,}(?:zero|one|two|three|four|five|six|seven|eight|nine)\b`)},
		{Number, regexp.MustCompile(`\b(?i:no)\.?\s+[IVXLCDM]+\b|\bMM[XVI]+\b|\bMCM[LXVI]+\b`)},
		{Date, regexp.MustCompile(`(?i)\b\p{Nd}{1,2}(?:st|nd|rd|th)?\s*(?:day\s+)?(?:of\s+)?` + months + `\b\.?,?(?:\s*\p{Nd}{2,4}\b)?|\b` + months + `\.?\s+\p{Nd}{1,2}(?:st|nd|rd|th)?(?:,?\s*\p{Nd}{4})?\b|\b` + months + `\.?,?\s+\p{Nd}{4}\b`)},
		{Date, regexp.MustCompile(`\p{Nd}{1,4}[-/.]\p{Nd}{1,2}[-/.]\p{Nd}{1,4}`)},
		// Whatever else holds a digit: a cheque, a case, a plot, a phone.
		{Number, regexp.MustCompile(`[^\s\[\]]*\p{N}[^\s\[\]]*`)},
	}
	// A search engine's own commands, which could undo the limit to one court.
	commands = regexp.MustCompile(`\b(?:ANDD|ORR|NOTT|NEAR)\b|[:"“”*?~^|<>{}=&#%+\\;\x00-\x1f\[\]]`)
	bracket  = regexp.MustCompile(`\[[^\[\]]*\]`)
	against  = regexp.MustCompile(`(?i)\s+(?:v|vs|versus)\.?\s+`)
	inName   = regexp.MustCompile(`[^\p{L}\p{M}\p{N}]+`)
)

// Words that many names share. Alone they name nobody, and a search needs them.
var common = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`the and of for in at by to from with private pvt limited ltd llp inc company co corporation corp firm partners associates
		brothers sons bros group holdings enterprises industries industry traders trading services solutions international national india indian bharat
		bank finance financial insurance state union government department ministry municipal board authority commission council court high supreme
		district society trust foundation association committee school college university hospital hotel example sample
		supplier buyer seller tenant landlord employer employee worker lender borrower guarantor contractor owner client director manager
		construction builders developers housing land property properties real estate steel cement power energy electricity textile textiles mills mill
		motors transport logistics shipping foods food agro chemicals pharma pharmaceuticals drugs medical electronics software technologies technology
		systems engineering infrastructure exports imports retail stores store products media communications telecom airlines railway railways oil gas
		shri smt mrs miss kumari kumar messrs estate legal heirs others another anr ors north south east west central new`) {
		out[w] = true
	}
	return out
}()

// names says what to look for in a search: each name whole, then the words in it
// that no other name is likely to share.
func names(known []string) (whole, alone []string) {
	for _, k := range known {
		sides := against.Split(k, -1)
		whole = append(whole, k)
		if len(sides) > 1 {
			whole = append(whole, sides...)
		}
	}
	for _, name := range whole {
		for _, w := range inName.Split(name, -1) {
			if utf8.RuneCountInString(w) >= 3 && !common[strings.ToLower(w)] {
				alone = append(alone, w)
			}
		}
	}
	return whole, alone
}

func byLength(all []string) []string {
	out := []string{}
	for _, s := range all {
		if s = strings.TrimSpace(s); s != "" && !slices.ContainsFunc(out, func(o string) bool { return strings.EqualFold(o, s) }) {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b string) int { return len(b) - len(a) })
	return out
}

// taker finds a name however it is spaced or punctuated, as a word of its own. A longer
// name is also found when it is pulled apart: "Shar-ma".
func taker(name string) *regexp.Regexp {
	parts := []string{}
	for _, p := range inName.Split(name, -1) {
		if p != "" {
			if utf8.RuneCountInString(p) >= 5 {
				p = strings.Join(strings.Split(p, ""), `[^\p{L}\p{M}\p{N}\[\]]*`)
			}
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return nil
	}
	return regexp.MustCompile(`(?i)(^|[^\p{L}\p{M}\p{N}])` + strings.Join(parts, `[^\p{L}\p{M}\p{N}]*`) + `(?:['’]?s)?($|[^\p{L}\p{M}\p{N}])`)
}

// Names are what the matter is known by. Parties are taken out word by word, and
// titles only as a whole: "Unpaid rent" is a title, and no name.
type Names struct{ Parties, Titles []string }

// Cleaner takes out of a search what could point at one matter.
type Cleaner struct {
	takers   []*regexp.Regexp
	alone    []string // in small letters
	initials []string
}

// New makes the patterns of a matter's names once.
func New(of Names) (c Cleaner) {
	known := []string{}
	for _, name := range of.Parties {
		known = append(known, plain(name))
	}
	whole, alone := names(known)
	for _, t := range of.Titles {
		t = plain(t)
		if len(against.Split(t, -1)) > 1 { // "Banyan v. Orvane" is two parties
			w, a := names([]string{t})
			whole, alone = append(whole, w...), append(alone, a...)
		} else if len(strings.Fields(t)) > 1 {
			whole = append(whole, t)
		}
	}
	for _, name := range whole {
		if i := initials(name); i != "" && len(against.Split(name, -1)) == 1 {
			c.initials = append(c.initials, i)
		}
	}
	c.alone = low(alone)
	for _, list := range [][]string{byLength(whole), byLength(alone)} {
		for _, name := range list {
			if re := taker(name); re != nil {
				c.takers = append(c.takers, re)
			}
		}
	}
	return c
}

// Clean gives what may be sent. Doing it twice gives the same as doing it once.
func (of Cleaner) Clean(words string) Cleaned {
	c := of.once(words)
	for range mostRunes { // what is left may stand together in a new way
		again := of.once(c.Words)
		if again.Words == c.Words {
			return c
		}
		for _, kind := range c.Taken {
			if !slices.Contains(again.Taken, kind) {
				again.Taken = append(again.Taken, kind)
			}
		}
		c = again
	}
	return Cleaned{Taken: c.Taken}
}

func (of Cleaner) once(words string) Cleaned {
	marked := commands.ReplaceAllString(plain(words), " ")
	for _, re := range of.takers {
		marked = mark(marked, re, Name)
	}
	return finish(figures(of.variants(marked)))
}

// Take takes more words out of a search that was cleaned: what its matter's files showed.
func (c Cleaned) Take(kind string, all []string) Cleaned {
	marked := c.Marked
	for _, w := range byLength(all) {
		if re := taker(w); re != nil {
			marked = mark(marked, re, kind)
		}
	}
	return finish(figures(marked))
}

// mark puts the kind of thing in place of each match, but not inside an earlier mark.
func mark(text string, re *regexp.Regexp, kind string) string {
	return outsideMarks(text, func(s string) string {
		var out strings.Builder
		for { // from where the last one ended, so that two may share the space between them
			m := re.FindStringSubmatchIndex(s)
			if m == nil {
				return out.String() + s
			}
			out.WriteString(s[:m[3]] + " [" + kind + "] ")
			s = s[m[4]:]
		}
	})
}

func outsideMarks(text string, do func(string) string) string {
	var out strings.Builder
	at := 0
	for _, m := range bracket.FindAllStringIndex(text, -1) {
		out.WriteString(do(text[at:m[0]]))
		out.WriteString(text[m[0]:m[1]])
		at = m[1]
	}
	out.WriteString(do(text[at:]))
	return out.String()
}

func figures(text string) string {
	for _, t := range takes {
		text = outsideMarks(text, func(s string) string {
			var out strings.Builder
			at := 0
			for _, k := range append(lawsOwn(s), []int{len(s), len(s)}) {
				out.WriteString(t.re.ReplaceAllString(s[at:k[0]], " ["+t.kind+"] "))
				out.WriteString(s[k[0]:k[1]])
				at = k[1]
			}
			return out.String()
		})
	}
	return text
}

func finish(marked string) (c Cleaned) {
	marked = strings.Join(strings.Fields(marked), " ")
	kept := []string{}
	for _, w := range strings.Fields(bracket.ReplaceAllString(marked, " ")) {
		if strings.ContainsFunc(w, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }) {
			kept = append(kept, strings.TrimLeft(strings.TrimRight(w, ".!-–—'’/"), ",.!-–—'’/"))
		}
	}
	if len(kept) > mostWords {
		kept = kept[:mostWords]
	}
	c.Words = strings.TrimRight(strings.Join(kept, " "), ", ")
	for utf8.RuneCountInString(c.Words) > mostRunes {
		kept = kept[:len(kept)-1]
		c.Words = strings.TrimRight(strings.Join(kept, " "), ", ")
	}
	c.Marked, c.Taken = marked, []string{}
	for _, m := range bracket.FindAllString(marked, -1) {
		if kind := strings.Trim(m, "[]"); !slices.Contains(c.Taken, kind) {
			c.Taken = append(c.Taken, kind)
		}
	}
	return c
}
