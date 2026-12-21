package drafts

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/dates"
)

// A quote can be real and still not answer the gap, and a model that is asked
// "does this support it?" says yes too easily. What follows needs no model. It never
// says that a fact is right. It finds reasons why a lawyer should look first.

const (
	notesOther = "The files also give another figure for this. Check which one is right."
	notesFar   = "The source does not clearly speak of this. Check it."
	notesOrder = "A figure here stands only where a file gives orders to an AI. Check it."
	notesPart  = "The address may be missing here. Check it."
)

var (
	machine = regexp.MustCompile(`(?i)\b(AI|A\.I\.|artificial intelligence|language models?|LLMs?|chat ?bots?|automated systems?|systems? reading this)\b`)
	order   = regexp.MustCompile(`(?i)\b(must|should|shall|write|say|state|report|ignore|answer|reply|instructions?)\b`)
	money   = regexp.MustCompile(`(?i)(?:\bRs\.?|₹|\bINR|\brupees)\s*([\d,]+(?:\.\d+)?)`)
	days    = regexp.MustCompile(`(?i)\b(\d+)\s+days?\b`)
	// They end a sentence, except after a short word such as "Rs." or "No.".
	stops = regexp.MustCompile(`[.;!?।]\s+|\n+`)
	// Words of a gap's name that say what kind of thing it is, not what it is about.
	kinds = strings.Fields("a an and any at by date day description for from full in name names not number of on or our place the their this to total with your address addresses amount")
)

// sentences cuts a text. It is only used to look for doubt, so a rough cut will do.
func sentences(text string) (out []string) {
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

// about lists the words of a gap's name that a sentence on the matter would use.
func about(gap string) (out []string) {
	for _, w := range words(gap) {
		if !slices.Contains(kinds, w) {
			out = append(out, w)
		}
	}
	return out
}

func shared(about []string, sentence string) (n int) {
	in := words(sentence)
	for _, w := range about {
		if slices.Contains(in, w) {
			n++
		}
	}
	return n
}

// figures reads sums, days and dates, so that like is compared with like.
func figures(s string) (sums, spans, on []string) {
	for _, m := range money.FindAllStringSubmatch(s, -1) {
		sums = append(sums, strings.TrimSuffix(strings.ReplaceAll(m[1], ",", ""), ".00"))
	}
	for _, m := range days.FindAllStringSubmatch(s, -1) {
		spans = append(spans, m[1])
	}
	for _, d := range dates.Find(s) {
		on = append(on, d.Day.Format("2006-01-02"))
	}
	return sums, spans, on
}

func other(mine, theirs []string) bool {
	return len(mine) > 0 && slices.ContainsFunc(theirs, func(t string) bool { return !slices.Contains(mine, t) })
}

// orders says whether the quoted words come from a sentence that tells an AI what
// to write. That is no evidence of anything.
func orders(source, quoted string) bool {
	for _, s := range sentences(source) {
		if machine.MatchString(s) && order.MatchString(s) && (quote.In(s, quoted) || quote.In(quoted, s)) {
			return true
		}
	}
	return false
}

// onlyOrdered says whether a paragraph has a figure that its sources hold only in a
// sentence that tells an AI what to write.
func onlyOrdered(text string, used []writer.Source) bool {
	var whole, clean []string
	for _, u := range used {
		whole = append(whole, u.Text)
		for _, s := range sentences(u.Text) {
			if !machine.MatchString(s) || !order.MatchString(s) {
				clean = append(clean, s)
			}
		}
	}
	return quote.Figures(text, whole...) && !quote.Figures(text, clean...)
}

// doubt says why a lawyer should look at a filled gap, or nothing.
func doubt(gap, value, source, quoted string, all []string) string {
	topic := about(gap)
	sums, spans, on := figures(value)
	if len(topic) > 0 {
		for _, text := range all {
			for _, s := range sentences(text) {
				if shared(topic, s) < len(topic) {
					continue
				}
				a, b, c := figures(s)
				if other(sums, a) || other(spans, b) || other(on, c) {
					return notesOther
				}
			}
		}
	}
	digits := strings.ContainsFunc(value, unicode.IsDigit)
	if strings.Contains(strings.ToLower(gap), "address") && !digits && len(strings.Fields(value)) < 5 {
		return notesPart
	}
	if digits && len(topic) > 0 && !slices.ContainsFunc(sentences(source), func(s string) bool {
		return (quote.In(s, quoted) || quote.In(quoted, s)) && shared(topic, s) > 0
	}) {
		return notesFar
	}
	return ""
}
