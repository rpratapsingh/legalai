package citator

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type Kind string

const (
	Overruled       Kind = "overruled"
	PartlyOverruled Kind = "partly_overruled"
	Disapproved     Kind = "disapproved" // said to be wrong, without the word overruled
	PerIncuriam     Kind = "per_incuriam"
	Doubted         Kind = "doubted"
	Referred        Kind = "referred"   // sent to a larger bench to look at again
	Superseded      Kind = "superseded" // changed by a statute
	Distinguished   Kind = "distinguished"
	Followed        Kind = "followed"
)

// Finding is one thing a judgment says happened to an older one.
type Finding struct {
	Cited        *Case
	By           *Case // nil when the text does not say which judgment did it
	Kind         Kind
	Sentence     string
	Passage      int // which of the texts given to Read
	SmallerBench bool
}

type span struct{ from, to int }

var (
	stopAt = regexp.MustCompile(`[.?!][”"’')\]]*\s+`)
	short  = regexp.MustCompile(`(?i)(?:^|[\s(\[.&])(?:v|vs|no|nos|ors|anr|etc|pt|sh|km|prof|lt|col|gen|capt|dr|mr|mrs|ms|smt|shri|sri|ltd|pvt|co|corp|corpn|inc|art|arts|sec|secs|s|ss|r|rs|u|p|para|paras|pp|cl|govt|comm|commr|supp|vol|ed|st|addl|asstt|dy|bros|engg|assn|dept|j|jj|c\.?j|cji|i\.?e|viz|cf|ibid|id|[a-z])$`)
)

// sentences cuts a text at full stops that end a sentence, not an abbreviation.
func sentences(text string) (out []span) {
	from := 0
	for _, m := range stopAt.FindAllStringIndex(text, -1) {
		if text[m[0]] == '.' && short.MatchString(text[from:m[0]]) {
			continue
		}
		next, _ := firstRune(text[m[1]:])
		if unicode.IsLower(next) {
			continue
		}
		out = append(out, span{from, m[1]})
		from = m[1]
	}
	if from < len(text) {
		out = append(out, span{from, len(text)})
	}
	return out
}

func firstRune(s string) (rune, bool) {
	for _, r := range s {
		return r, true
	}
	return 0, false
}

var (
	signal = regexp.MustCompile(`(?i)over-?\s?rul|good\s+law|correct\s+law|not\s+correct|lay(?:s|ing)?\s+down\s+the\s+law\s+correctly|correctly\s+decided|wrongly\s+decided|per\s+incuriam|doubt|larger\s+bench|distinguish|follow|reiterat|affirmed|approved`)

	// What a lawyer argued is not what a court decided.
	argued = regexp.MustCompile(`(?i)\b(?:counsel|solicitor|advocate|submits?|submitted|submission|contends?|contended|contention|urged|argued|argues?|canvassed|according\s+to\s+(?:the\s+)?(?:appellant|respondent|petitioner|mr|shri))`)
	unsure = regexp.MustCompile(`(?i)\b(?:whether|assuming|not\s+that\s+the|cannot\s+(?:be\s+(?:said|deemed|taken)|have\s+the\s+effect)|upon\s+accepting|(?:not\s+)?prepared\s+to\s+(?:hold|say)|did\s+not\s+(?:state|say|hold)|criticism|unable\s+to|(?:not|nothing)\b[^;]{0,240}\bpossible\s+to\s+hold|no\s+observation|lead\s+us\s+to|persuade\w*|cannot\s+agree|if\s+(?:the|this|that)|no\s+reason\s+to|not\s+necessary|need\s+not|unnecessary|question\s+(?:is|arises|was)|seeks?|sought|prayer|asked)\b`)

	overrule   = regexp.MustCompile(`(?i)\bover-?\s?rul(?:ed|es|ing|e)\b`)
	notCase    = regexp.MustCompile(`(?i)\b(?:objections?|contentions?|pleas?|arguments?|submissions?|requests?|protests?|exceptions?|demurrer|orders?\s+of\s+the)\b`)
	notDone    = regexp.MustCompile(`(?i)\b(?:to\s+be|should|could|can|cannot|not|never|may|would|might|will|nor|neither|unless|until|power\s+to|entitled\s+to|competent\s+to|refused\s+to|declined\s+to)\s+(?:\w+\s+){0,2}$`)
	byStatute  = regexp.MustCompile(`(?i)\b(?:legislatively|statutorily|by\s+(?:the\s+)?(?:legislature|parliament|amend\w+|statute))\b`)
	passive    = regexp.MustCompile(`(?i)\b(?:is|are|was|were|be|been|being|stands?|stood)\b[^.;]{0,45}$`)
	active     = regexp.MustCompile(`(?i)\b(?:has|have|had|having)\s+(?:\w+ly\s+)?$`)
	byNext     = regexp.MustCompile(`(?i)^\s+(?:by|in)\b`)
	backward   = regexp.MustCompile(`(?i)^\s+(?:that|this|the\s+said|the\s+same|it|them|those|these)\b`)
	measure    = regexp.MustCompile(`(?i)\b(?:contrary\s+to|inconsistent\s+with|against|conflicts?\s+with|in\s+view\s+of|in\s+the\s+light\s+of|relying\s+(?:up)?on|on\s+the\s+basis\s+of|as\s+held\s+in|according\s+to|take\s+note\s+of|notice\s+of|ignor\w+|overlook\w+|attention\s+to|drawn\s+to)\b[^;]{0,170}$|\b(?:following|since|after)\b[^.;]{0,90}$`)
	compared   = regexp.MustCompile(`(?i)\b(?:contrary\s+to|inconsistent\s+with|conflict\w*\s+with|in\s+view\s+of|in\s+the\s+light\s+of|on\s+the\s+basis\s+of|following|relying|and\s+held|held\s+(?:in|that)|see\s+also|this\s+court\s+(?:has|had|held)|affirm\w*|upheld|approv\w+)\b`)
	reports    = regexp.MustCompile(`(?i)\b(?:where|wherein|held\s+that|holding\s+that|by\s+which|observed\s+that|laid\s+down\s+that|said\s+that|stated\s+that|ruled\s+that)\b`)
	itsView    = regexp.MustCompile(`(?i)\b(?:views?|decisions?|judge?ments?|law)\b[^,;]*\b(?:in|of)\b`)
	lowerDid   = regexp.MustCompile(`(?i)\b(?:decided|delivered|rendered|overruled)\s+by\s+(?:the\s+|a\s+)?(?:\w+\s+){0,5}?(?:high\s+court|of\s+that\s+court)`)
	vague      = regexp.MustCompile(`(?i)\b(?:above|aforesaid|aforementioned|former|earlier)\s+(?:views?|decisions?)\b`)
	opening    = regexp.MustCompile(`(?i)(?:^|[.:;,"“]\s*)\W*(?:(?:but|and|thus|also|even|however),?\s+)?in\s+(?:the\s+\w+\s+case,?\s+)?(?:namely,?\s+)?(?:the\s+case\s+of\s+)?$`)
	another    = regexp.MustCompile(`(?i)\b(?:views?|decisions?|judge?ments?|cases?|rulings?|law\s+laid)\b`)
	relative   = regexp.MustCompile(`(?i)\b(?:which|that)\b`)
	otherThan  = regexp.MustCompile(`(?i)\bhigh\s+courts?\b`)
	past       = regexp.MustCompile(`(?i)\b(?:was|were|been|had|has|have|stood|already|since|later|subsequently)\b[^.;]{0,45}$`)
	ourVoice   = regexp.MustCompile(`(?i)\b(?:we|hereby|i\s+(?:would|am)|our\s+(?:opinion|view))\b`)
	plural     = regexp.MustCompile(`(?i)\b(?:both|these|those|decisions|judge?ments|cases|views)\b`)
	agent      = regexp.MustCompile(`(?i)\b(?:by|in|vide|through)\b`)
	partly     = regexp.MustCompile(`(?i)\b(?:to\s+(?:that|this|the)\s+(?:limited\s+)?extent|in\s*so\s*far\s+as|insofar|partly|partially|in\s+part|with\s+the\s+qualifier|on\s+(?:this|that)\s+point)\b`)
	pointsBack = regexp.MustCompile(`(?i)\b(?:the\s+said|the\s+aforesaid|the\s+above|aforementioned|both\s+(?:these|the)|these|those|that|this|said)\s+(?:two\s+|three\s+)?(?:decisions?|judge?ments?|views?|cases?|observations?|authorit\w+)\b`)

	wrongLaw  = regexp.MustCompile(`(?i)\b(?:(?:not|no\s+longer|never|cannot|can\s+no\s+longer)\s+(?:\w+\s+){0,5}?(?:good|correct)\s+law|(?:does|do|did|has|have)\s+not\s+(?:\w+\s+){0,3}?(?:correctly\s+)?la(?:y|id|ys)\s+(?:down\s+)?(?:the\s+)?(?:correct|good)\s+(?:law|proposition|position)|(?:does|do|did)\s+not\s+correctly\s+lay\s+down|not\s+(?:been\s+)?(?:correctly|rightly)\s+decided|wrongly\s+decided|not\s+lay(?:ing)?\s+down\s+the\s+law\s+correctly)\b|\b(?:is|are|was|were)\s+not\s+correct\s*(?:[.;,]|$)`)
	incuriam  = regexp.MustCompile(`(?i)\bper\s+incuriam\b`)
	noIncuria = regexp.MustCompile(`(?i)\b(?:not|never|cannot|nor|concept|doctrine|principle|rule|maxim|meaning|ignored|problem|question|nothing)\b[^;]{0,50}$`)
	doubt     = regexp.MustCompile(`(?i)\bdoubt(?:ed|ing|s)?\b`)
	correct   = regexp.MustCompile(`(?i)\b(?:correctness|reconsider\w*|re-?consideration|re-?visit\w*)\b`)
	correctOf = regexp.MustCompile(`(?i)\b(?:correctness\s+of|reconsider\w*|re-?consideration)\b`) // not "doubt of its correctness"
	noDoubt   = regexp.MustCompile(`(?i)\b(?:no|not|never|without|beyond|any|reasonable|cannot\s+be)\s+(?:\w+\s+){0,2}$`)
	toLarger  = regexp.MustCompile(`(?i)\brefer(?:red|ring|ence)?\b[^.;]{0,90}\blarger\s+bench\b`)
	differ    = regexp.MustCompile(`(?i)\bdistinguish(?:ed|able|ing)\b`)
	notDiffer = regexp.MustCompile(`(?i)^\s+(?:from|between|feature|jurist|member|offences?|facts|lawyer|judge|author|career|service)|^\s+(?:and\s+)?(?:learned|senior)`)
	follow    = regexp.MustCompile(`(?i)\b(?:followed|reiterated|reaffirmed|affirmed|approved)\b`)
	notFollow = regexp.MustCompile(`(?i)\b(?:not|never|cannot|nor|dis)\s*(?:been\s+)?(?:\w+\s+)?$`)
)

// Clean undoes marks left by the page layout, so a name split over two lines
// can be read.
func Clean(s string) string {
	s = strings.NewReplacer("\ufffe", "", "\u00ad", "", "\u00a0", " ").Replace(s)
	return strings.Join(strings.Fields(s), " ")
}

type nick struct {
	c     *Case
	words []string // must all appear; one word alone needs "case" or "supra" after it
	side  map[string]bool
}

// nicknames are the short forms a judge may use later: one party's main words.
func (r *Register) nicknames(m Mention) (out []nick) {
	rare := 0.45 * math.Log(float64(len(r.cases)+1)) // in a few cases of a large library
	for _, side := range []party{m.Left, m.Right} {
		var strong []string
		for _, w := range side {
			if !filler[w] && len(w) > 3 && r.w(w) > rare {
				strong = append(strong, w)
			}
		}
		if len(strong) == 0 { // "M.P. Sharma": a common surname, but clear enough within one judgment
			for _, w := range side {
				if !filler[w] && !place[w] && len(w) > 3 {
					strong = []string{w}
				}
			}
		}
		if len(strong) > 2 {
			strong = strong[:2]
		}
		if len(strong) > 0 {
			all := map[string]bool{}
			for _, w := range side {
				all[w] = true
			}
			for _, w := range split(m.Case.Title) {
				all[w] = true
			}
			out = append(out, nick{m.Case, strong, all})
		}
	}
	return out
}

// initials before a short name: "in D.K. Abdul Khader's case".
var initials = regexp.MustCompile(`(?:[A-Z]\.?\s*){1,4}$`)

// place names are in hundreds of titles and never identify a case by themselves.
var place = words(`uttar pradesh madhya andhra himachal tamil nadu west bengal punjab haryana bihar kerala karnataka maharashtra gujarat rajasthan orissa odisha assam delhi bombay calcutta madras mysore commissioner collector income sales board municipal corporation bank insurance electricity university development authority director general secretary superintendent officer inspector central excise customs house industries mills works society association trust council committee workmen management national india indian steel food life services service public commission union`)

var word = regexp.MustCompile(`[A-Za-z][A-Za-z]+`)
var caseAfter = regexp.MustCompile(`(?i)^(?:['’]?s)?\W{0,3}(?:\w+\W+){0,3}?(?:case|supra|judge?ment|decision)(?:\b|\d)`)

// shortForms finds short forms in a sentence.
func shortForms(sentence string, known []nick) (out []Mention) {
	type at struct {
		w          string
		start, end int
	}
	var ws []at
	for _, x := range word.FindAllStringIndex(sentence, -1) {
		if unicode.IsUpper(rune(sentence[x[0]])) {
			ws = append(ws, at{strings.ToLower(sentence[x[0]:x[1]]), x[0], x[1]})
		}
	}
	for _, n := range known {
		if len(n.words) == 1 && slices.ContainsFunc(known, func(o nick) bool { return o.c != n.c && slices.Contains(o.words, n.words[0]) }) {
			continue // two cases in this judgment answer to that name
		}
		for i, a := range ws {
			if !near(a.w, n.words[0]) {
				continue
			}
			end := a.end
			if len(n.words) == 2 {
				if i+1 >= len(ws) {
					continue
				}
				ok := false
				for _, b := range ws[i+1 : min(i+4, len(ws))] {
					if b.start-a.end < 30 && near(b.w, n.words[1]) {
						ok, end = true, b.end
						break
					}
				}
				if !ok {
					continue
				}
			} else if !caseAfter.MatchString(sentence[end:]) {
				continue
			}
			// "Ram Sarup" is not the case whose party is "Pritam Sarup".
			if i > 0 && ws[i-1].end+1 == a.start && !n.side[ws[i-1].w] && !notInName[ws[i-1].w] && !filler[ws[i-1].w] {
				continue
			}
			if otherCourt.MatchString(tail(sentence, a.start, 130)) || otherCourt.MatchString(initials.ReplaceAllString(tail(sentence, a.start, 130), "")) {
				continue
			}
			out = append(out, Mention{Case: n.c, Start: a.start, End: end})
			break
		}
	}
	return out
}

// Read goes through one judgment in order and returns what it says about others.
func (r *Register) Read(self *Case, texts []string) []Finding {
	var known []nick
	has := map[string]bool{}
	var out []Finding
	seen := map[string]bool{}
	lastText, lastNamed := "", []Mention(nil) // the sentence before, for "the said decision"
	for n, text := range texts {
		text = Clean(text)
		full := r.Find(text, self.Decided)
		for _, s := range sentences(text) {
			one := text[s.from:s.to]
			var named []Mention
			for _, m := range full {
				if m.Start < s.from || m.Start >= s.to {
					continue
				}
				m.Start, m.End = m.Start-s.from, min(m.End, s.to)-s.from
				named = append(named, m) // an unknown case still takes its place in the sentence
				if m.Case != nil {
					for _, k := range r.nicknames(m) {
						id := k.c.ID.String() + strings.Join(k.words, " ")
						if !has[id] {
							has[id] = true
							known = append(known, k)
						}
					}
				}
			}
			if signal.MatchString(one) {
				all := withShort(one, named, known)
				before := withShort(lastText, lastNamed, known)
				for _, f := range judge(self, one, all, before, strings.HasPrefix(strings.TrimSpace(text), "“") || strings.HasPrefix(strings.TrimSpace(text), `"`)) {
					if f.Cited == nil || f.Cited.ID == self.ID || f.By != nil && (f.By.ID == f.Cited.ID || f.By.Decided.Before(f.Cited.Decided)) {
						continue
					}
					f.Passage, f.Sentence = n, trim(one)
					f.SmallerBench = f.By != nil && f.By.Bench > 0 && f.By.Bench < f.Cited.Bench && (f.Kind == Overruled || f.Kind == PartlyOverruled || f.Kind == Disapproved)
					id := string(f.Kind) + f.Cited.ID.String()
					if f.By != nil {
						id += f.By.ID.String()
					}
					if !seen[id] {
						seen[id] = true
						out = append(out, f)
					}
				}
			}
			lastText, lastNamed = one, named
		}
	}
	return out
}

var someCase = regexp.MustCompile(`\b([A-Z][A-Za-z.]*[a-z](?:\s+[A-Z][A-Za-z.]*){0,3})\s*(?:(?:['’]\s?s)?\s+(?:\(?\d*\)?\s*)?case(?:\b|\d)|,?\s*\(supra\))`)

// withShort adds the cases a sentence names only by a short form.
func withShort(s string, named []Mention, known []nick) []Mention {
	all := named
	for _, m := range shortForms(s, known) {
		if !overlaps(all, m) {
			all = append(all, m)
		}
	}
	// A short name we cannot place still takes its place in the sentence.
	// Otherwise what is said about it would fall on the next case we do know.
	for _, x := range someCase.FindAllStringSubmatchIndex(s, -1) {
		if m := (Mention{Start: x[2], End: x[1]}); !overlaps(all, m) {
			all = append(all, m)
		}
	}
	order(all)
	return all
}

func trim(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > 700 {
		return string(r[:700]) + "…"
	}
	return s
}

func overlaps(all []Mention, m Mention) bool {
	for _, a := range all {
		if m.Start < a.End && a.Start < m.End {
			return true
		}
	}
	return false
}

func order(ms []Mention) {
	for i := 1; i < len(ms); i++ {
		for j := i; j > 0 && ms[j].Start < ms[j-1].Start; j-- {
			ms[j], ms[j-1] = ms[j-1], ms[j]
		}
	}
}

// doing takes out "the decision of this Court in", whose "in" names no agent.
var doing = regexp.MustCompile(`(?i)\b(?:decisions?|judge?ments?|views?|principles?|law|ratio|dictum)\b[^.;]{0,50}?\bin\b`)

// didIt: "both were considered by a larger Bench in X and were overruled" makes X
// the judgment that did it.
var didIt = regexp.MustCompile(`(?i)\b(?:considered|examined|noticed|explained|discussed|dealt\s+with|came\s+up)\b[^;]{0,90}\bin\s+(?:the\s+case\s+of\s+)?$`)

// aside is a clause between commas: "in X, wherein Section 309 was struck down, is".
var aside = regexp.MustCompile(`(?i),\s*(?:wherein|in\s+which|where)\b[^,]{0,170},`)

var supra = regexp.MustCompile(`(?i)^\W*(?:supra|['’]?s)?\W*(?:case)?`)

var list = regexp.MustCompile(`(?i)^[\s,;&().\d]*(?:(?:and|as\s+well\s+as|the|decisions?|judge?ments?|in|case|cases|supra|of|this|court|also|majority|minority|views?|s|['’])[\s,;&().\d]*)*$`)

// newClause: "Overruling X, in Y the Court held" does not put Y in the list.
var legislature = regexp.MustCompile(`(?i)\b(?:legislatures?|parliament|amendments?)\b`)

// doctrine: "prospective overruling" names a rule, and overrules nothing.
var doctrine = regexp.MustCompile(`(?i)\b(?:prospective(?:ly)?|doctrine\s+of|principle\s+of|theory\s+of)\s+$`)

// joined asks for a real link. Two names side by side are not a list.
var joined = regexp.MustCompile(`(?i)[,;&]|\band\b|\bas\s+well\s+as\b`)

var newClause = regexp.MustCompile(`(?i),\s*in\s*$`)

// together returns the case at i and those listed with it: "X, Y and Z".
func together(s string, ms []Mention, i int) []*Case {
	out := []*Case{ms[i].Case}
	for j := i; j > 0 && ms[j].Start >= ms[j-1].End && list.MatchString(s[ms[j-1].End:ms[j].Start]) && joined.MatchString(s[ms[j-1].End:ms[j].Start]); j-- {
		out = append(out, ms[j-1].Case)
	}
	for j := i; j+1 < len(ms) && ms[j+1].Start >= ms[j].End && list.MatchString(s[ms[j].End:ms[j+1].Start]) && joined.MatchString(s[ms[j].End:ms[j+1].Start]) && !newClause.MatchString(s[ms[j].End:ms[j+1].Start]); j++ {
		out = append(out, ms[j+1].Case)
	}
	return out
}

func lastBefore(ms []Mention, at int) int {
	k := -1
	for i, m := range ms {
		if m.End <= at {
			k = i
		}
	}
	return k
}

func firstAfter(ms []Mention, at int) int {
	for i, m := range ms {
		if m.Start >= at {
			return i
		}
	}
	return -1
}

// tail is the last n bytes before a place, cut at a letter. -1 is the end.
func tail(s string, at, n int) string {
	if at < 0 {
		at = len(s)
	}
	return strings.ToValidUTF8(s[max(0, at-n):at], "")
}

func judge(self *Case, sentence string, mentions, before []Mention, quotes bool) (out []Finding) {
	if argued.MatchString(sentence) || lowerDid.MatchString(sentence) {
		return nil
	}
	add := func(kind Kind, by *Case, cases ...*Case) {
		for _, c := range cases {
			if c != nil {
				out = append(out, Finding{Cited: c, By: by, Kind: kind})
			}
		}
	}
	// object is what the words at `at` speak about, when it stands before them.
	object := func(at int) []*Case {
		if i := lastBefore(mentions, at); i >= 0 {
			between := aside.ReplaceAllString(sentence[mentions[i].End:at], " ")
			lead := sentence[:mentions[i].Start]
			// "In X the earlier view was overruled" speaks about the view, not X,
			// and "contrary to X" makes X the measure, not the thing judged.
			if didIt.MatchString(lead) || opening.MatchString(lead) && another.MatchString(supra.ReplaceAllString(between, "")) && !relative.MatchString(between) && !itsView.MatchString(lead) || reports.MatchString(between) || measure.MatchString(lead) && !relative.MatchString(between) {
				return nil
			}
			return together(sentence, mentions, i)
		}
		if len(before) > 0 && pointsBack.MatchString(sentence[:at]) && !otherThan.MatchString(sentence[:at]) {
			if plural.MatchString(sentence[:at]) {
				var all []*Case
				for _, m := range before {
					all = append(all, m.Case)
				}
				return all
			}
			return []*Case{before[len(before)-1].Case}
		}
		return nil
	}
	voice := func(at int) *Case {
		if quotes || past.MatchString(tail(aside.ReplaceAllString(sentence[:at], " "), -1, 60)) && !strings.Contains(strings.ToLower(tail(sentence, at, 20)), "hereby") {
			return nil
		}
		return self
	}

	if !unsure.MatchString(sentence) {
		for _, match := range overrule.FindAllStringIndex(sentence, -1) {
			lead := tail(sentence, match[0], 60)
			if notDone.MatchString(lead) || doctrine.MatchString(lead) {
				continue
			}
			kind := Overruled
			if partly.MatchString(sentence) {
				kind = PartlyOverruled
			}
			if byStatute.MatchString(tail(sentence, match[0], 30)) || byStatute.MatchString(sentence[match[1]:min(len(sentence), match[1]+30)]) {
				kind = Superseded
			}
			isPassive := strings.HasSuffix(strings.ToLower(sentence[match[0]:match[1]]), "ruled") && !active.MatchString(lead) && (passive.MatchString(lead) || byNext.MatchString(sentence[match[1]:]))
			next := firstAfter(mentions, match[1])
			if isPassive {
				from := 0
				if i := lastBefore(mentions, match[0]); i >= 0 {
					from = mentions[i].End
				}
				if notCase.MatchString(sentence[from:match[0]]) {
					continue
				}
				by := voice(match[0])
				if next >= 0 && mentions[next].Start-match[1] < 220 && agent.MatchString(sentence[match[1]:mentions[next].Start]) {
					by = mentions[next].Case
				}
				if kind == Superseded {
					by = nil
				}
				add(kind, by, object(match[0])...)
				continue
			}
			if legislature.MatchString(tail(sentence, match[0], 120)) {
				continue // what a legislature may or may not do
			}
			if next < 0 || mentions[next].Start-match[1] > 160 || notCase.MatchString(sentence[match[1]:mentions[next].Start]) || compared.MatchString(sentence[match[1]:mentions[next].Start]) {
				continue
			}
			if backward.MatchString(sentence[match[1]:]) {
				continue // "overruled that decision in X": X did it, and the rest is unclear
			}
			var by *Case
			if i := lastBefore(mentions, match[0]); i >= 0 {
				by = mentions[i].Case
			} else if ourVoice.MatchString(sentence[:match[0]]) && !quotes {
				by = self
			}
			add(kind, by, together(sentence, mentions, next)...)
		}
		for _, x := range wrongLaw.FindAllStringIndex(sentence, -1) {
			if len(out) == 0 {
				add(Disapproved, voice(x[0]+min(12, x[1]-x[0])), object(x[0])...)
			}
		}
		for _, x := range incuriam.FindAllStringIndex(sentence, -1) {
			if !noIncuria.MatchString(tail(sentence, x[0], 70)) {
				add(PerIncuriam, voice(x[0]), object(x[0])...)
			}
		}
		for _, x := range doubt.FindAllStringIndex(sentence, -1) {
			if noDoubt.MatchString(tail(sentence, x[0], 30)) || !correctOf.MatchString(sentence) {
				continue
			}
			if i := firstAfter(mentions, x[1]); i >= 0 && mentions[i].Start-x[1] < 120 && !byNext.MatchString(sentence[x[1]:]) {
				if !vague.MatchString(sentence[x[1]:mentions[i].Start]) {
					add(Doubted, nil, together(sentence, mentions, i)...)
				}
			} else if !correct.MatchString(sentence[x[1]:]) { // "doubted the correctness of" something unnamed
				add(Doubted, nil, object(x[0])...)
			}
		}
		if x := toLarger.FindStringIndex(sentence); x != nil && correct.MatchString(sentence) && len(mentions) > 0 && !notDone.MatchString(tail(sentence, x[0], 40)) {
			c := correct.FindStringIndex(sentence)
			if i := firstAfter(mentions, c[1]); i >= 0 {
				add(Referred, nil, together(sentence, mentions, i)...)
			} else {
				add(Referred, nil, object(c[0])...)
			}
		}
	}
	if len(out) > 0 {
		return out
	}
	for _, x := range differ.FindAllStringIndex(sentence, -1) {
		if notDiffer.MatchString(sentence[x[1]:]) || notDone.MatchString(tail(sentence, x[0], 30)) || strings.HasSuffix(strings.ToLower(tail(sentence, x[0], 4)), "as ") {
			continue
		}
		if i := firstAfter(mentions, x[1]); i >= 0 && mentions[i].Start-x[1] < 60 && !passive.MatchString(tail(sentence, x[0], 25)) {
			add(Distinguished, nil, together(sentence, mentions, i)...)
		} else {
			add(Distinguished, nil, object(x[0])...)
		}
	}
	for _, x := range follow.FindAllStringIndex(sentence, -1) {
		if len(out) > 0 || notFollow.MatchString(tail(sentence, x[0], 25)) {
			continue
		}
		// "X was followed by this Court in Y": X was followed, and Y did it.
		i := firstAfter(mentions, x[1])
		if i >= 0 && mentions[i].Start-x[1] < 60 && !agent.MatchString(doing.ReplaceAllString(sentence[x[1]:mentions[i].Start], "")) {
			add(Followed, nil, together(sentence, mentions, i)...)
		} else if i := lastBefore(mentions, x[0]); i >= 0 && x[0]-mentions[i].End < 80 && passive.MatchString(tail(sentence, x[0], 30)) {
			add(Followed, nil, together(sentence, mentions, i)...)
		}
	}
	return out
}
