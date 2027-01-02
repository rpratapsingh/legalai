package relations

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"legalai.local/legalai/libs/go/dates"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/quote"
)

// The kinds of relation. "from replies to to".
const (
	RepliesTo  = "replies_to"
	AttachedTo = "attached_to"
	Changes    = "changes"
	MadeUnder  = "made_under"
	Proves     = "proves"
	Decides    = "decides"
	Mentions   = "mentions"
)

// papers lists the words for each kind of paper, in English and Hindi.
var papers = map[string][]string{
	"notice":         {"legal notice", "notice", "नोटिस", "सूचना पत्र"},
	"reply":          {"reply", "response", "rejoinder", "जवाब", "प्रत्युत्तर"},
	"letter":         {"letter", "email", "e-mail", "पत्र", "ईमेल"},
	"agreement":      {"agreement", "contract", "lease", "lease deed", "sale deed", "deed", "memorandum of understanding", "mou", "अनुबंध", "करार", "समझौता", "पट्टा", "इकरारनामा"},
	"amendment":      {"amendment", "amending agreement", "amendment agreement", "addendum", "supplementary agreement", "supplemental agreement", "संशोधन"},
	"purchase order": {"purchase order", "work order", "क्रय आदेश"},
	"invoice":        {"invoice", "tax invoice", "bill", "बीजक", "बिल", "चालान"},
	"receipt":        {"receipt", "payment receipt", "रसीद"},
	"proof":          {"bank statement", "statement of account", "certificate", "delivery challan", "challan", "प्रमाण पत्र"},
	"cheque":         {"cheque", "चेक"},
	"order":          {"order", "judgment", "decree", "award", "आदेश", "निर्णय"},
	"application":    {"application", "petition", "complaint", "plaint", "appeal", "आवेदन", "याचिका"},
	"report":         {"report", "minutes", "affidavit", "रिपोर्ट", "शपथ पत्र"},
}

// family joins the kinds that one paper may be called by. A notice is often cited
// as a letter.
var family = map[string]string{"notice": "letter", "reply": "letter", "amendment": "agreement", "cheque": "receipt", "proof": "receipt"}

func familyOf(paper string) string {
	if f := family[paper]; f != "" {
		return f
	}
	return paper
}

var paperOf = map[string]string{}

const edge = `[^\p{L}\p{M}\p{N}]`

var paperWords = func() *regexp.Regexp {
	var all []string
	for kind, words := range papers {
		for _, w := range words {
			paperOf[w] = kind
			all = append(all, regexp.QuoteMeta(w))
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) }) // the longest first
	return regexp.MustCompile(`(?i)(?:^|` + edge + `)(` + strings.Join(all, "|") + `)(?:s|es)?(?:$|` + edge + `)`)
}()

type word struct {
	paper   string
	at, end int
}

// findPapers gives every word for a paper, in order.
func findPapers(text string) (out []word) {
	for from := 0; from < len(text); {
		m := paperWords.FindStringSubmatchIndex(text[from:])
		if m == nil {
			break
		}
		at, end := from+m[2], from+m[3]
		out = append(out, word{paperOf[strings.ToLower(text[at:end])], at, end})
		from = end
	}
	return out
}

var turnsAway = regexp.MustCompile(`(?i)\b(?:to|for|under|of|regarding|about|against|dated|in|between|from|on)\b`)

// PaperOf says what kind of paper a title names. "Reply to the legal notice" is a
// reply, and "Lease amendment" is an amendment.
func PaperOf(title string) string {
	head := title
	if at := turnsAway.FindStringIndex(title); at != nil {
		head = title[:at[0]]
	}
	if w := findPapers(head); len(w) > 0 {
		return w[len(w)-1].paper
	}
	if w := findPapers(title); len(w) > 0 {
		return w[0].paper
	}
	return ""
}

var (
	clues = regexp.MustCompile(`(?i)\b(?:dated|annex\w*|exhibit|enclos\w*|attach\w*|repl(?:y|ies|ied)|response|receipts?|invoices?|amend\w*|addendum|supplement\w*|pursuant|supersed\w*|(?:no|ref)\s*[.:])|दिनांक|संलग्न|अनुलग्नक|परिशिष्ट|जवाब|उत्तर|रसीद|बीजक|संशोधन|नोटिस|अनुबंध|आदेश|क्रमांक`)
	// A number follows such a word and holds a figure: "No. INV/2024/101".
	numbered = regexp.MustCompile(`(?i)(?:\bno|\bnumber|\bref(?:erence)?(?:\s+no)?|क्रमांक|संख्या)\s*[.:]*\s*[:\-–]?\s*([\p{L}\p{N}][\p{L}\p{N}/\-–.()]*)`)
	ownDate  = regexp.MustCompile(`(?im)^\s*(?:date|dated|दिनांक)\s*[:\-–]?\s*(.{6,40})$`)
	ours     = regexp.MustCompile(`(?i)\bour\b|हमार[ेाी]`)
	yours    = regexp.MustCompile(`(?i)\byour?\b|\bआपके?\b`)
)

// Clue says whether a passage may name another paper, so that the model reads only
// those. What it misses is measured by evals/relations.yaml.
func Clue(text string) bool { return clues.MatchString(text) || len(dates.Find(text)) > 0 }

// plainNumber drops what scans and writers change in a number.
func plainNumber(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func hasDigit(s string) bool { return strings.ContainsFunc(s, unicode.IsDigit) }

func isDate(s string) bool { return len(dates.Find(s)) > 0 }

// numbersIn gives the numbers written in a text, as written.
func numbersIn(text string) (out []string) {
	for _, m := range numbered.FindAllStringSubmatch(text, -1) {
		if n := strings.Trim(m[1], ".,-–()"); hasDigit(n) && !isDate(n) {
			out = append(out, n)
		}
	}
	return out
}

// owns says whether a number in a file's first lines is its own: the words just
// before it name this kind of paper, or none, and it is not "your ref".
func owns(text, number, paper string) bool {
	at := strings.Index(text, number)
	if at < 0 || len(plainNumber(number)) < 2 || !hasDigit(number) || isDate(number) {
		return false
	}
	line := text[:at]
	if cut := strings.LastIndexAny(line, "\n;।"); cut >= 0 {
		line = line[cut+1:]
	}
	if yours.MatchString(line) {
		return false
	}
	named := findPapers(line)
	if len(named) == 0 {
		// "Ref. AB/12" stands for itself only near the start of a line.
		return len(strings.Fields(line)) <= 4
	}
	return paper != "" && named[len(named)-1].paper == paper && len(named) == 1
}

var (
	titles = regexp.MustCompile(`(?i)\b(?:m/s|messrs|mr|mrs|ms|dr|shri|smt|sri|pvt|private|ltd|limited|llp|co|company|and|the|of)\b\.?|श्रीमती|श्री|मेसर्स`)
	spaces = func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r) }
)

func nameWords(s string) []string {
	return strings.FieldsFunc(strings.ToLower(titles.ReplaceAllString(s, " ")), spaces)
}

// sameParty says whether one name holds the other. One short word is not enough.
func sameParty(a, b string) bool {
	x, y := nameWords(a), nameWords(b)
	if len(x) > len(y) {
		x, y = y, x
	}
	if len(x) == 0 || len(x) == 1 && len([]rune(x[0])) < 5 {
		return false
	}
	return !slices.ContainsFunc(x, func(w string) bool { return !slices.Contains(y, w) })
}

var (
	attach  = regexp.MustCompile(`(?i)\b(?:annex\w*|exhibit|enclos\w*|attach\w*)\b|संलग्न|अनुलग्नक|परिशिष्ट`)
	belongs = regexp.MustCompile(`(?i)\b(?:annex\w*|exhibit|enclos\w*|attach\w*|schedule)\b(?:\s+[\w"'-]+){0,2}\s+(?:to|with)\s+(?:the|our|your|an?)\b|\bforming part of\b`)
	answers = regexp.MustCompile(`(?i)\b(?:in (?:reply|response|answer) to|this (?:reply|response|rejoinder) to|reply to your|repl(?:ies|ying) to|respon(?:ds|ding) to|with reference to your|refer to your)\b|के (?:जवाब|उत्तर) में|का (?:जवाब|उत्तर)`)
	alters  = regexp.MustCompile(`(?i)\b(?:amend(?:s|ment|ing)?|modif(?:y|ies|ying)|supersed(?:es|ing)|replac(?:es|ing)|var(?:y|ies|ying)|in place of|addendum|supplement\w*|to the|of the)\b|संशोधन|संशोधित`)
	altered = regexp.MustCompile(`(?i)\bas (?:amended|modified|varied)\b`)
	under   = regexp.MustCompile(`(?i)\b(?:under|pursuant to|in pursuance of|in terms of|as per|in accordance with|according to|against)\b[^.;]{0,40}$`)
	underHi = regexp.MustCompile(`के (?:तहत|अनुसार|अंतर्गत|अधीन)`)
	toward  = regexp.MustCompile(`(?i)\b(?:towards?|against|payment (?:of|for)|in respect of|in full|for)\b|बाबत|भुगतान|के लिए`)
	denied  = regexp.MustCompile(`(?i)\b(?:no|not|never|without|failed)\b(?:\s+\w+){0,3}\s+(?:reply|replied|response|respond\w*)\b`)
)

// Relate says how the paper a quote names belongs to the file it stands in. own is
// the kind of this file, and at is where the quote names the other paper. Only
// words in the quote decide; without them it is a mention. turned means that the
// other paper belongs to this file, as an annexure does.
func Relate(own, named, words string, at int) (kind string, turned bool) {
	before := words[:min(max(at, 0), len(words))]
	switch {
	case belongs.MatchString(words):
		return AttachedTo, false
	case attach.MatchString(words):
		return AttachedTo, true
	case own == "amendment" && familyOf(named) == "agreement" && alters.MatchString(words) && !altered.MatchString(words):
		return Changes, false
	case answers.MatchString(words) && familyOf(named) == "letter" && !denied.MatchString(words) && own != "order":
		return RepliesTo, false
	case familyOf(own) == "receipt" && (named == "invoice" || named == "purchase order" || familyOf(named) == "agreement") && toward.MatchString(words):
		return Proves, false
	case own == "order" && named == "application":
		return Decides, false
	case (familyOf(named) == "agreement" || named == "purchase order") && own != named && (under.MatchString(before) || underHi.MatchString(words)):
		return MadeUnder, false
	}
	return Mentions, false
}

// spotted is a paper that a sentence names with its number or date, found by plain
// code: "Purchase Order No. 12 dated 3 May 2024".
type spotted struct {
	named
	quote string
	first bool // no other paper is named before it in the text
}

// spot finds them all. A model often passes over the plainest ones, and it still
// finds those that carry neither a number nor a date.
func spot(text string) (out []spotted) {
	first := true
	for _, s := range doubt.Sentences(text) {
		words := findPapers(s)
		for i, w := range words {
			zone := s[w.end:]
			if i+1 < len(words) {
				zone = s[w.end:words[i+1].at]
			}
			n := named{paper: w.paper, at: w.at}
			if m := numbered.FindStringSubmatchIndex(zone); m != nil && m[0] <= 12 {
				if x := strings.Trim(zone[m[2]:m[3]], ".,-–()"); hasDigit(x) && !isDate(x) {
					n.number = x
				}
			}
			if d := dates.Find(zone); len(d) > 0 && !d[0].NoYear {
				if at := strings.Index(zone, d[0].Written); at >= 0 && at <= 50 {
					n.day = d[0].Day.Format("2006-01-02")
				}
			}
			if n.number != "" || n.day != "" {
				out = append(out, spotted{n, s, first})
			}
			first = false
		}
	}
	return out
}

// whole widens a quote to the sentence it stands in, which often says how the two
// papers belong together.
func whole(text, q string) string {
	for _, s := range doubt.Sentences(text) {
		if len([]rune(s)) <= longestQuote && quote.In(s, q) {
			return s
		}
	}
	return q
}

const longestQuote = 600

// named is the other paper as the quote itself names it.
type named struct {
	paper, day, number string
	at                 int // of the word for the paper
}

// read takes the date and number a model points to, and keeps only what stands in
// the quote. The word for the paper is the nearest one before them.
func read(words, sayDate, sayNumber, sayPaper string) (out named, ok bool) {
	anchor := -1
	if n := strings.Trim(strings.TrimSpace(sayNumber), ".,"); n != "" && len(plainNumber(n)) > 1 && hasDigit(n) && !isDate(n) {
		if at := strings.Index(words, n); at >= 0 {
			out.number, anchor = n, at
		}
	}
	found := dates.Find(words)
	said := dates.Find(sayDate)
	for _, d := range found {
		if d.NoYear || len(found) > 1 && (len(said) == 0 || !said[0].Day.Equal(d.Day)) {
			continue
		}
		out.day = d.Day.Format("2006-01-02")
		if at := strings.Index(words, d.Written); at >= 0 && anchor < 0 {
			anchor = at
		}
		break
	}
	if out.number == "" {
		if all := numbersIn(words); len(all) == 1 && len(found) < 2 {
			out.number = all[0]
			if anchor < 0 {
				anchor = strings.Index(words, all[0])
			}
		}
	}
	all := findPapers(words)
	if len(all) == 0 {
		return out, false
	}
	pick := all[0]
	if anchor >= 0 {
		for _, w := range all {
			if w.end <= anchor {
				pick = w
			}
		}
	} else if p := PaperOf(sayPaper); p != "" {
		for _, w := range all {
			if w.paper == p {
				pick = w
				break
			}
		}
	}
	out.paper, out.at = pick.paper, pick.at
	return out, true
}
