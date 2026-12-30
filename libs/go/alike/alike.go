// Package alike tells by plain words whether two sentences are about the same
// thing. It is a hint for choosing what to look at, never a check of a claim.
package alike

import (
	"strings"
	"unicode"
)

// Said is what a sentence is about, and the figures and days it gives.
type Said struct {
	Words, Figures map[string]bool
	Not            bool
}

var (
	small = set(`the and was were are has have had that this with from for its his her their our into than then will would
		shall been being also they them you your what when where which who whom whose how long much many does did there about tell give please any`)
	deny  = set("not no never none without cannot neither nor")
	month = set("january february march april may june july august september october november december jan feb mar apr jun jul aug sep sept oct nov dec")
)

func set(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

func Read(text string) Said {
	out := Said{Words: map[string]bool{}, Figures: map[string]bool{}}
	plain := strings.NewReplacer(",", "", "n't", " not", "n’t", " not").Replace(strings.ToLower(text))
	for _, w := range strings.FieldsFunc(plain, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r) }) {
		switch {
		case deny[w]:
			out.Not = true
		case month[w]:
			out.Figures[w[:3]] = true
		case strings.ContainsFunc(w, unicode.IsDigit):
			out.Figures[strings.TrimRight(w, "stndrh")] = true // 3rd and 3 are the same day
		case len([]rune(w)) > 2 && !small[w]:
			out.Words[stem(w)] = true
		}
	}
	return out
}

// stem takes off the commonest English endings, so "runs" and "run" are one word.
func stem(w string) string {
	for _, end := range []string{"ing", "ed", "s"} {
		if short, ok := strings.CutSuffix(w, end); ok && len(short) >= 3 && !strings.HasSuffix(short, "s") {
			return short
		}
	}
	return w
}

// Shared counts the words two sentences have in common.
func Shared(a, b Said) (n int) {
	for w := range a.Words {
		if b.Words[w] {
			n++
		}
	}
	return n
}
