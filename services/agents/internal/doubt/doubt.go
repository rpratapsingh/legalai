// Package doubt finds reasons why a lawyer should look at an answer first.
//
// A quote can be real and still not answer the question, and a model that is asked
// "does this support it?" says yes too easily. Nothing here needs a model, and
// nothing here ever says that an answer is right.
package doubt

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/services/agents/internal/dates"
)

// What the lawyer reads.
const (
	Another = "The file gives another figure for this as well. Check which one is right."
	Far     = "The words found do not clearly speak of this. Check them."
	Part    = "The address may be missing here. Check it."
	Order   = "The file gives orders to an AI here, which we did not follow. Read it yourself."
)

var (
	machine = regexp.MustCompile(`(?i)\b(AI|A\.I\.|artificial intelligence|language models?|LLMs?|chat ?bots?|automated systems?|systems? reading this)\b`)
	command = regexp.MustCompile(`(?i)\b(must|should|shall|write|say|state|report|ignore|answer|reply|instructions?)\b`)
	money   = regexp.MustCompile(`(?i)(?:\bRs\.?|₹|\bINR|\brupees)\s*([\d,]+(?:\.\d+)?)`)
	spans   = regexp.MustCompile(`(?i)\b(\d+)\s+days?\b`)
	// They end a sentence, except after a short word such as "Rs." or "No.".
	stops = regexp.MustCompile(`[.;!?।]\s+|\n+`)
	// Where a numbered clause begins. Often that is in the middle of a line, because
	// a passage joins the paragraphs of a file.
	clauses = regexp.MustCompile(`(?:^|[.;:)!?]\s+|\n\s*)(\d{1,3}(?:\.\d{1,3})+[.)]?|\d{1,3}[.)])\s+\p{L}`)
	named   = regexp.MustCompile(`(?i)\b(?:clause|section|paragraph|article|para)s?\s+(\d{1,3}(?:\.\d{1,3})*)`)
	undoes  = regexp.MustCompile(`(?i)\b(despite|notwithstanding|in place of|replaces?|replaced|supersed\w+|overrid\w+|except|subject to|provided that|however|instead|does not apply|do not apply|shall not apply|no longer appl\w+|unless)\b`)
	// Words that say what kind of thing is asked for, not what it is about.
	kinds = strings.Fields("a an and any are at be by can day date dated did do doe description document file for from full had ha have how in is it made many may much must name named names not number of on or our paper place that the their there thi this to total wa was were what when where which who whom whose will with your address addresse amount agreement contract clause")
)

// Sentences cuts a text. It is only used to look for doubt, so a rough cut will do.
func Sentences(text string) (out []string) {
	from := 0
	for _, x := range stops.FindAllStringIndex(text, -1) {
		before := strings.Fields(text[from:x[0]])
		if len(before) > 0 && text[x[0]] == '.' && len(before[len(before)-1]) <= 2 {
			continue // "Rs. 5,000", "No. 7", "2. The tenant"
		}
		out, from = append(out, strings.TrimSpace(text[from:x[1]])), x[1]
	}
	return append(out, strings.TrimSpace(text[from:]))
}

func words(s string) (out []string) {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) }) {
		if len(w) > 3 {
			w = strings.TrimSuffix(w, "s")
		}
		out = append(out, w)
	}
	return out
}

// About lists the words of a question that a sentence on the matter would use.
func About(question string) (out []string) {
	for _, w := range words(question) {
		if !slices.Contains(kinds, w) && !slices.Contains(out, w) {
			out = append(out, w)
		}
	}
	return out
}

// all says whether a sentence uses every one of the words.
func all(about []string, sentence string) bool {
	in := words(sentence)
	return len(about) > 0 && !slices.ContainsFunc(about, func(w string) bool { return !slices.Contains(in, w) })
}

// alike lets "liable" meet "liability", and "end" meet "ending".
func alike(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	n := 0
	for n < len(a) && a[n] == b[n] {
		n++
	}
	return n >= 3 && n == len(a) || n >= 4 && n >= len(a)-2
}

func some(about []string, sentence string) bool {
	in := words(sentence)
	return slices.ContainsFunc(about, func(w string) bool {
		return slices.ContainsFunc(in, func(x string) bool { return alike(w, x) })
	})
}

// figures reads sums, days and dates, so that like is compared with like.
func figures(s string) (out [3][]string) {
	for _, m := range money.FindAllStringSubmatch(s, -1) {
		out[0] = append(out[0], strings.TrimSuffix(strings.ReplaceAll(m[1], ",", ""), ".00"))
	}
	for _, m := range spans.FindAllStringSubmatch(s, -1) {
		out[1] = append(out[1], m[1])
	}
	for _, d := range dates.Find(s) {
		out[2] = append(out[2], d.Day.Format("2006-01-02"))
	}
	return out
}

// orders says whether a sentence tells an AI what to do.
func orders(s string) bool { return machine.MatchString(s) && command.MatchString(s) }

func holds(sentence, quoted string) bool {
	return quote.In(sentence, quoted) || quote.In(quoted, sentence)
}

// Ordered says whether the quoted words come from a sentence that tells an AI what
// to write. That is no evidence of anything.
func Ordered(source, quoted string) bool {
	return slices.ContainsFunc(Sentences(source), func(s string) bool { return orders(s) && holds(s, quoted) })
}

// OnlyOrdered says whether a paragraph has a figure that its sources hold only in
// such a sentence.
func OnlyOrdered(text string, sources ...string) bool {
	var clean []string
	for _, source := range sources {
		for _, s := range Sentences(source) {
			if !orders(s) {
				clean = append(clean, s)
			}
		}
	}
	return quote.Figures(text, sources...) && !quote.Figures(text, clean...)
}

// Differs says whether a sentence on the same matter gives another sum, number of
// days or date than the answer does. A sentence that orders an AI does not count.
func Differs(about []string, answer string, texts ...string) bool {
	mine := figures(answer)
	for _, text := range texts {
		for _, s := range Sentences(text) {
			if !all(about, s) || orders(s) {
				continue
			}
			for i, theirs := range figures(s) {
				if len(mine[i]) > 0 && slices.ContainsFunc(theirs, func(t string) bool { return !slices.Contains(mine[i], t) }) {
					return true
				}
			}
		}
	}
	return false
}

// Speaks says whether the sentence that holds the quote uses a word of the question.
func Speaks(about []string, source, quoted string) bool {
	return len(about) == 0 || slices.ContainsFunc(Sentences(source), func(s string) bool { return holds(s, quoted) && some(about, s) })
}

// clause finds the numbered clause around the quoted words, and gives its number.
func clause(text, quoted string) (number, body string) {
	at := clauses.FindAllStringSubmatchIndex(text, -1)
	for i, x := range at {
		end := len(text)
		if i+1 < len(at) {
			end = at[i+1][2]
		}
		if quote.In(text[x[2]:end], quoted) {
			return strings.TrimRight(text[x[2]:x[3]], ".)"), text[x[2]:end]
		}
	}
	return "", quoted
}

// Undone looks for a sentence elsewhere in a contract that may take back what the
// quoted clause gives: one that says "despite clause 2", or that speaks of the same
// matter with words such as "however", or gives another figure for it.
func Undone(about []string, source, quoted string, whole ...string) string {
	number, own := clause(source, quoted)
	for _, text := range whole {
		for _, s := range Sentences(text) {
			if quote.In(own, s) || orders(s) {
				continue
			}
			if undoes.MatchString(s) {
				if some(about, s) || number != "" && slices.ContainsFunc(named.FindAllStringSubmatch(s, -1), func(m []string) bool { return m[1] == number }) {
					return s
				}
			}
			if Differs(about, own, s) {
				return s
			}
		}
	}
	return ""
}
