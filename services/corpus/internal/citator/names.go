// Package citator finds out what later judgments did to earlier ones. Plain
// rules read one sentence at a time, so every result can be traced to words a
// lawyer can check.
package citator

import (
	"math"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Case is one judgment in the library.
type Case struct {
	ID      uuid.UUID
	Title   string
	Decided time.Time
	Bench   int
	Keys    []string
}

type party []string

type entry struct {
	*Case
	left, right party
}

// Register finds a case by its citation or by its name and date.
type Register struct {
	cases  []entry
	byKey  map[string]*Case
	byWord map[string][]int // a word in either party's name, to the cases
	weight map[string]float64
}

// These words say nothing about which case it is.
var filler = words(`and anr another ors others other etc the of shri sri smt kumari dr mr mrs ms m s messrs ltd limited pvt private p co company corp corpn corporation by lrs lr legal representatives dead thr through a an in re for on to ex parte versus v vs & state union india government govt appellant respondent petitioner case`)

func words(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

var (
	notWord = regexp.MustCompile(`[^a-z0-9]+`)
	fullVs  = regexp.MustCompile(`(?i)\sversus\b\s*`)
	shortVs = regexp.MustCompile(`(?i)\s(?:v|vs)\b\.?\s*`)
	// letters set one by one: "S.B.P.", "U. P.", "A.K."
	letters = regexp.MustCompile(`\b(?:[a-z]\s*[.]?\s+|[a-z]\.)+[a-z]?\b\.?`)
	messrs  = regexp.MustCompile(`\bm\s*/\s*s\b\.?`)
	initial = regexp.MustCompile(`\b[A-Z]\.?\s*$`) // "E." before "V. Chinnaiah"
	states  = map[string]string{"up": "uttar pradesh", "mp": "madhya pradesh", "ap": "andhra pradesh", "hp": "himachal pradesh", "tn": "tamil nadu", "wb": "west bengal", "uoi": "union india", "govt": "government",
		"engg": "engineering", "corpn": "corporation", "dev": "development", "mfg": "manufacturing", "assn": "association", "elect": "electricity", "bd": "board", "comm": "commissioner", "commr": "commissioner", "univ": "university", "muncpl": "municipal"}
)

// split cuts a name into words. Letters set apart are joined, so "S.B.P." and
// "SBP" agree, and a State's short name becomes its full one.
func split(s string) (out party) {
	s = messrs.ReplaceAllString(strings.ToLower(s), " ")
	s = letters.ReplaceAllStringFunc(s, func(x string) string { return " " + notWord.ReplaceAllString(x, "") + " " })
	for _, w := range notWord.Split(s, -1) {
		if full, ok := states[w]; ok {
			out = append(out, strings.Fields(full)...)
		} else if len(w) > 2 {
			out = append(out, w)
		}
	}
	return out
}

// Parties cuts "X v. Y" into the words of each side.
func Parties(title string) (left, right party) {
	at := fullVs.FindStringIndex(title)
	if at == nil {
		for _, x := range shortVs.FindAllStringIndex(title, -1) {
			if !initial.MatchString(title[:x[0]]) {
				at = x
				break
			}
		}
	}
	if at == nil {
		return split(title), nil
	}
	return split(title[:at[0]]), split(title[at[1]:])
}

func NewRegister(cases []Case) *Register {
	r := &Register{byKey: map[string]*Case{}, byWord: map[string][]int{}, weight: map[string]float64{}}
	for i := range cases {
		c := &cases[i]
		e := entry{Case: c}
		e.left, e.right = Parties(c.Title)
		r.cases = append(r.cases, e)
		for _, k := range c.Keys {
			r.byKey[k] = c
		}
		seen := map[string]bool{}
		for _, w := range append(append(party{}, e.left...), e.right...) {
			if !seen[w] {
				seen[w] = true
				r.byWord[w] = append(r.byWord[w], i)
			}
		}
	}
	for w, in := range r.byWord {
		r.weight[w] = math.Log(float64(len(cases)+1) / float64(len(in)))
		if filler[w] {
			r.weight[w] *= 0.15
		}
	}
	return r
}

func (r *Register) w(word string) float64 {
	if w, ok := r.weight[word]; ok {
		return w
	}
	if filler[word] {
		return 0.3
	}
	return math.Log(float64(len(r.cases) + 1))
}

// near allows one wrong letter in a longer word, which scans often have.
func near(a, b string) bool {
	if a == b {
		return true
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(a) < 5 || len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) == len(b) {
		return a[i+1:] == b[i+1:]
	}
	return a[i:] == b[i+1:]
}

// agree says how much of one side's name is found in the other, 0 to 1.
func (r *Register) agree(want, have party) float64 {
	var sum, hit float64
	for _, a := range want {
		x := r.w(a)
		sum += x
		for _, b := range have {
			if near(a, b) {
				hit += x
				break
			}
		}
	}
	if sum == 0 {
		return 0
	}
	return hit / sum
}

// ByKey finds a case by a citation.
func (r *Register) ByKey(key string) *Case { return r.byKey[key] }

// ByName finds the one case with these parties, decided between two dates. Two
// equally good matches give none: a wrong link is worse than a missing one.
func (r *Register) ByName(left, right party, from, to time.Time) *Case {
	count := map[int]float64{}
	for _, w := range append(append(party{}, left...), right...) {
		if len(r.byWord[w]) < len(r.cases)/20+5 {
			for _, i := range r.byWord[w] {
				count[i]++
			}
		}
	}
	type score struct {
		i int
		s float64
	}
	var best []score
	for i := range count {
		c := r.cases[i]
		if c.Decided.Before(from) || c.Decided.After(to) {
			continue
		}
		l, rt := both(r.agree(left, c.left), r.agree(c.left, left)), both(r.agree(right, c.right), r.agree(c.right, right))
		if l < 0.55 || rt < 0.45 {
			continue
		}
		// The same parties may have had several judgments. Nearest the date wins.
		best = append(best, score{i, l + rt - 0.1*min(float64(to.Year()-c.Decided.Year()), 3)})
	}
	if len(best) == 0 {
		return nil
	}
	sort.Slice(best, func(a, b int) bool { return best[a].s > best[b].s || best[a].s == best[b].s && best[a].i < best[b].i })
	if len(best) > 1 && best[0].s-best[1].s < 0.08 {
		return nil
	}
	return r.cases[best[0].i].Case
}

// both leans on how much of the cited name is found. Titles often list more
// people than a judge writes out.
func both(cited, title float64) float64 { return 0.75*cited + 0.25*title }
