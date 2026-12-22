package dates

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Length is how long a time limit is, and which way it runs.
type Length struct {
	Count  int
	Unit   string // "hour", "day", "week", "month" or "year"
	Before bool   // "not later than 7 days before the hearing"
	Cannot string // why we must not work out an end date; a key of whyNot
}

// Limit is a time limit such as "within fifteen days of receipt". Written and
// Sentence are exactly as in the file.
type Limit struct {
	Length
	Written  string
	Sentence string
	// Start is set only when the same passage leaves no doubt about it.
	Start        *time.Time
	StartWritten string
}

var whyNot = map[string]string{
	"hours":        "This limit is in hours. Work it out from the exact time.",
	"working_days": "This limit is in working days, and we do not know the holidays. Work out the date yourself.",
	"clear_days":   "This limit is in clear days, which are counted differently. Work out the date yourself.",
	"length":       "The words do not give one whole length of time. Work out the date yourself.",
	"first_day":    "The words may count the first day too. Work out the date yourself.",
	"window":       "The words describe a stretch of time before a day, not a last day. Work out the dates yourself.",
}

// WhyNot explains in plain words why a limit has no end date from us.
func (l Length) WhyNot() string { return whyNot[l.Cannot] }

// End works out the last day. The starting day is not counted. A limit in
// months ends on the same day of the month, or on the month's last day when
// there is no such day.
func (l Length) End(start time.Time) (time.Time, bool) {
	if l.Cannot != "" || l.Count < 1 {
		return time.Time{}, false
	}
	n := l.Count
	if l.Before {
		n = -n
	}
	switch l.Unit {
	case "day":
		return start.AddDate(0, 0, n), true
	case "week":
		return start.AddDate(0, 0, 7*n), true
	case "year":
		n *= 12
	case "month":
	default:
		return time.Time{}, false
	}
	first := time.Date(start.Year(), start.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(start.Day(), last)-1), true
}

// Counted says how End counted, so a lawyer can check it.
func (l Length) Counted(start time.Time) string {
	unit, way := l.Unit, "after"
	if l.Count != 1 {
		unit += "s"
	}
	if l.Before {
		way = "before"
	}
	s := fmt.Sprintf("%d calendar %s %s %s. That first day is not counted.", l.Count, unit, way, start.Format("2 January 2006"))
	if end, ok := l.End(start); ok && (l.Unit == "month" || l.Unit == "year") && end.Day() != start.Day() {
		s += " The last month has no such day, so its last day is used."
	}
	return s + " Holidays and court rules are not considered."
}

var numberWord = map[string]int{
	"a": 1, "an": 1, "one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7, "eight": 8, "nine": 9, "ten": 10,
	"eleven": 11, "twelve": 12, "thirteen": 13, "fourteen": 14, "fifteen": 15, "sixteen": 16, "seventeen": 17, "eighteen": 18, "nineteen": 19,
	"twenty": 20, "thirty": 30, "forty": 40, "fourty": 40, "fifty": 50, "sixty": 60, "seventy": 70, "eighty": 80, "ninety": 90,
}

// count reads a number in figures, English or Hindi. It returns 0 for words
// that are not one whole number, such as "thirty forty" or "डेढ" (one and a half).
func count(s string) int {
	s = strings.ToLower(strings.TrimSpace(s))
	if n := number(s); n > 0 {
		return n
	}
	if left, right, ok := strings.Cut(s, "सौ"); ok {
		hundreds, rest := 1, 0
		if left = strings.TrimSpace(left); left != "" {
			hundreds = hindiNumber[left]
		}
		if right = strings.TrimSpace(right); right != "" {
			if rest = hindiNumber[right]; rest == 0 {
				return 0
			}
		}
		return hundreds*100 + rest
	}
	if n := hindiNumber[s]; n > 0 {
		return n
	}
	left, right, hundreds := strings.Cut(s, "hundred")
	if !hundreds {
		return underHundred(left)
	}
	n := 1
	if strings.TrimSpace(left) != "" {
		if n = underHundred(left); n < 1 || n > 9 {
			return 0
		}
	}
	right = strings.TrimPrefix(strings.TrimSpace(right), "and")
	if strings.TrimSpace(right) == "" {
		return n * 100
	}
	rest := underHundred(right)
	if rest == 0 {
		return 0
	}
	return n*100 + rest
}

func underHundred(s string) int {
	w := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || unicode.IsSpace(r) })
	switch {
	case len(w) == 1:
		return numberWord[w[0]]
	case len(w) == 2 && numberWord[w[0]] >= 20 && numberWord[w[1]] > 0 && numberWord[w[1]] < 10:
		return numberWord[w[0]] + numberWord[w[1]]
	}
	return 0
}

var (
	words   = `(?:` + anyOf(numberWord) + `|hundred)\b`
	figures = `(\d{1,3}|` + words + `(?:(?:\s+and)?[\s\-]+` + words + `)*)`
	// Groups: number, "and a half", the number again in brackets, a second number, the unit.
	english = `\b` + figures + `(\s+and\s+(?:a\s+)?half)?(?:\s*\(\s*` + figures + `(?:\s+only)?\s*\))?(?:\s*(?:to|or|-|–)\s*` + figures + `)?` +
		`[\s\-]*(?:(?:clear|working|business|court|calendar|consecutive|continuous)[\s\-]+)*(hours?|hrs?|days?|weeks?|fortnights?|months?|years?|yrs?)\b`
	filler = `(?:(?:a|an|the|such|said|further|next|maximum|additional|initial|statutory|time|limit|period|span|space|of|not|more|than|exceeding)\s+)*`

	// "within 30 days", with or without a starting point.
	opened = regexp.MustCompile(`(?i)\b(?:within|(?:not|no)\s+later\s+than|not\s+beyond|latest\s+by|(?:before|by|on|upon|after)\s+(?:the\s+)?(?:expiry|expiration|end)\s+of)\s+` + filler + english)
	// "at least 7 days before", which counts only together with "before".
	least = regexp.MustCompile(`(?i)\b(?:at\s+least|(?:not|no)\s+less\s+than|minimum\s+of)\s+` + english)
	// "30 days", which counts only when a starting point follows.
	bare = regexp.MustCompile(`(?i)` + english)

	link       = regexp.MustCompile(`(?i)^\s+(?:(?:to\s+be\s+)?(?:reckoned|counted|calculated|computed|running|commencing|beginning|starting)\s+)?(from|of|after|following)\s+(?:and\s+including\s+)?`)
	firstDay   = regexp.MustCompile(`(?i)commencing|beginning|starting|including`)
	backwards  = regexp.MustCompile(`(?i)^\s+(?:before|prior\s+to|in\s+advance\s+of|preceding)\s+`)
	thereafter = regexp.MustCompile(`(?i)^\s+(?:thereafter|therefrom)\b`)
	own        = regexp.MustCompile(`(?i)^['’]s?(?:\s+time\b)?`) // "fifteen days' time"
	noLimit    = regexp.MustCompile(`(?i)^\s+(?:ago|old|of\s+age)\b`)
	another    = regexp.MustCompile(`(?i)^\s*(?:,|and|,\s*and|plus|or)?\s*` + figures + `[\s\-]*(?:days?|weeks?|months?|years?)\b`)
	partBefore = regexp.MustCompile(`(?i)(?:\d[.,/\-]|\bhalf\s+|\b(?:days?|weeks?|months?|years?)\s*,?\s*(?:and\s+|or\s+)?)$`)

	those  = `(?:(?:the|this|that|such|said|aforesaid|its|his|her|their|your|our|actual)\s+)*`
	events = `(?:receipt|service|delivery|communication|publication|execution|completion|commencement|possession|dishonour|intimation|hearing|expiry|filing|issue|termination)`
	papers = `(?:(?:legal|demand|impugned|final|interim|statutory|sale|lease|rent)\s+)*(?:notice|order|judgment|judgement|decree|award|agreement|deed|contract|letter|invoice|bill|summons|application|appeal|petition|memo|cheque)`

	start   = regexp.MustCompile(`(?i)^` + those + `(?:date|day|` + events + `|` + papers + `|demand|knowledge|making)\b`)
	startOf = regexp.MustCompile(`(?i)^` + those + `(?:date|receipt|service\s+of)\b`)

	// What may stand between the link and a date that is certainly the start.
	// "of receipt of the notice dated ..." is missing here on purpose: the
	// notice's date is not the day it was received.
	straight = regexp.MustCompile(`(?i)^(?:the\s+)?(?:date\s+(?:of\s+|,?\s*(?:i\.e\.|namely|being)\s*,?\s*))?(?:the\s+)?$`)
	paper    = regexp.MustCompile(`(?i)^(?:the\s+date\s+of\s+)?` + those + papers + `\s*,?\s*(?:dated|dt\.?|of)\s*(?:the\s+)?$`)
	event    = regexp.MustCompile(`(?i)^(?:the\s+date\s+of\s+)?` + those + events + `(?:\s+of\s+` + those + papers + `)?(?:\s+(?:fixed|listed|held))?\s+(?:on|for)\s+(?:the\s+)?$`)
	sameDate = regexp.MustCompile(`(?i)^(?:that|such|(?:the\s+)?(?:said|aforesaid))\s+date\b`)
	dateOf   = regexp.MustCompile(`(?i)^\s+of\b`)
	thisOne  = regexp.MustCompile(`(?i)^(?:the\s+date\s+of\s+)?this\s+(` + papers + `)\b`)

	orElse    = regexp.MustCompile(`(?i)^\s*,?\s*(?:or\b|/|या(?:\s|$)|अथवा)`)
	moreDates = regexp.MustCompile(`(?i)^\s*,?\s*(?:and|to|till|until|up\s*to|-|–|और|से)\s*(?:the\s+)?$`)
	inclusive = regexp.MustCompile(`(?i)^\s*,?\s*\(?(?:both\s+days\s+)?inclusive`)
	depends   = regexp.MustCompile(`(?i)whichever|(?:later|earlier)\s+of|\bexten(?:d|sion)|जो\s+भी|बढा`)
	wordEnd   = regexp.MustCompile(`[\s,;:()।]|\.(?:\s|$)`)
	lastWords = regexp.MustCompile(`(?i)^(?:shall|must|will|should|may|can|failing|or|if|unless|to|and|whichever|without|he|she|they|we|you)$`)
)

var (
	hindiWords   = `(?:(?:(?:एक|दो|तीन|चार|पांच|छह|सात|आठ|नौ)\s*)?सौ(?:\s+(?:` + anyOf(hindiNumber) + `))?|` + anyOf(hindiNumber) + `|डेढ|ढाई)`
	hindiFigures = `(\b\d{1,3}|` + hindiWords + `)`
	// Groups: number, the number again in brackets, a second number, "working", the unit.
	hindiLength = hindiFigures + `(?:\s*\(\s*` + hindiFigures + `\s*\))?(?:\s*(?:से|या|-|–)\s*` + hindiFigures + `)?\s*(कार्यकारी\s*|कार्य\s*)?` +
		`(घंटों|घंटे|घण्टों|घण्टे|दिनों|दिन|दिवसों|दिवस|सप्ताहों|सप्ताह|हफ्तों|हफ्ते|पखवाडे|महीनों|महीने|महीना|माह|मास|वर्षों|वर्ष|सालों|साल)`
	inside       = `(?:भीतर|अंदर|अन्दर)`
	hindiWithin  = regexp.MustCompile(hindiLength + `(?:(?:\s+के)?\s+` + inside + `|\s+(?:की|के)\s+(?:समयावधि|अवधि|समय\s*सीमा|समय)\s+(?:के\s+` + inside + `|में))`)
	hindiBefore  = regexp.MustCompile(`से\s+(?:(?:कम\s+से\s+कम|न्यूनतम)\s+)?` + hindiLength + `\s+(?:पहले|पूर्व)`)
	hindiPart    = regexp.MustCompile(`(?:साढे|सवा|पौने|\d[.,/\-]|(?:दिन|सप्ताह|महीने|महीना|माह|वर्ष|साल)\s*,?\s*(?:और|एवं|तथा|व|या)?)\s*$`)
	hindiNow     = regexp.MustCompile(`(?:आज|अब)\s*$`)
	hindiStart   = regexp.MustCompile(`^,?\s*(?:(?:की|के)\s+(?:तिथि|तारीख|दिनांक)\s+)?से\s+(?:(?:अगले|आगामी|अधिकतम|न्यूनतम|कम\s+से\s+कम)\s+)?$`)
	hindiSame    = regexp.MustCompile(`(?:उक्त|उस|उसी)\s+(?:तिथि|तारीख|दिनांक)\s+से\s+(?:(?:अगले|आगामी|अधिकतम)\s+)?$`)
	hindiOr      = regexp.MustCompile(`(?:या|अथवा|से|और)\s+(?:दिनांक\s*)?$`)
	hindiLead    = regexp.MustCompile(`(?:[^\s।,;:()]+\s+){0,6}(?:से|के)\s+$`)
	hindiUnits   = []struct{ start, unit string }{{"घ", "hour"}, {"दि", "day"}, {"स", "week"}, {"ह", "week"}, {"प", "fortnight"}, {"म", "month"}, {"व", "year"}}
	unitsInShort = map[byte]string{'h': "hour", 'd': "day", 'w': "week", 'f': "fortnight", 'm': "month", 'y': "year"}
)

// reader looks for limits in one passage.
type reader struct {
	text  string // simplified
	all   sentences
	dates []hit
	out   []spot
}

type spot struct {
	Length
	at, end int
	start   *hit
}

// FindLimits returns the time limits in the order they appear. It shows words
// that may not matter rather than leave out words that may.
func FindLimits(text string) []Limit {
	plain, place := simplify(text)
	r := &reader{text: plain, all: split(plain), dates: scan(plain)}
	r.english()
	r.hindi()
	slices.SortFunc(r.out, func(a, b spot) int { return a.at - b.at })
	all := split(text)
	var out []Limit
	for _, s := range r.out {
		from, to := place[s.at], place[s.end]
		l := Limit{Length: s.Length, Written: strings.Join(strings.Fields(text[from:to]), " "), Sentence: all.at(from, to)}
		if s.start != nil {
			l.Start, l.StartWritten = &s.start.day, strings.Trim(text[place[s.start.at]:place[s.start.end]], " ,-\n")
		}
		out = append(out, l)
	}
	return out
}

func (r *reader) group(m []int, i int) string {
	if m[2*i] < 0 {
		return ""
	}
	return r.text[m[2*i]:m[2*i+1]]
}

// taken says whether a place belongs to a limit already found.
func (r *reader) taken(from, to int) bool {
	for _, s := range r.out {
		if from < s.end && to > s.at {
			return true
		}
	}
	return false
}

func (r *reader) english() {
	for _, m := range opened.FindAllStringSubmatchIndex(r.text, -1) {
		r.readEnglish(m, "opened")
	}
	for _, m := range least.FindAllStringSubmatchIndex(r.text, -1) {
		r.readEnglish(m, "least")
	}
	for _, m := range bare.FindAllStringSubmatchIndex(r.text, -1) {
		r.readEnglish(m, "bare")
	}
}

func (r *reader) readEnglish(m []int, how string) {
	if r.taken(m[0], m[1]) {
		return
	}
	place := spot{at: m[0], end: m[1]}
	place.Count, place.Unit = count(r.group(m, 1)), unitsInShort[strings.ToLower(r.group(m, 5))[0]]
	place.fortnight()
	phrase, rest := strings.ToLower(r.text[m[0]:m[1]]), r.text[m[1]:]
	if o := own.FindStringIndex(rest); o != nil {
		place.end += o[1]
		rest = r.text[place.end:]
	}
	if noLimit.MatchString(rest) {
		return
	}
	again, second := r.group(m, 3), r.group(m, 4)
	switch {
	case place.Count == 0, r.group(m, 2) != "", second != "", again != "" && count(again) != place.Count, how != "opened" && partBefore.MatchString(r.text[max(0, m[2]-20):m[2]]):
		place.Cannot = "length"
	case place.Unit == "hour":
		place.Cannot = "hours"
	case strings.Contains(phrase, "working"), strings.Contains(phrase, "business"), strings.Contains(phrase, "court"):
		place.Cannot = "working_days"
	case strings.Contains(phrase, "clear"):
		place.Cannot = "clear_days"
	}
	if a := another.FindStringIndex(rest); a != nil { // "one year and six months"
		place.Cannot = "length"
		place.end += a[1]
		rest = r.text[place.end:]
	}

	if b := backwards.FindStringIndex(rest); b != nil && how != "bare" {
		place.Before = true
		if place.Cannot == "" && strings.HasPrefix(phrase, "within") {
			place.Cannot = "window"
		}
		r.follow(&place, place.end+b[1])
		return
	}
	if how == "least" {
		return
	}
	if t := thereafter.FindStringIndex(rest); t != nil {
		place.end += t[1]
		r.out = append(r.out, place)
		return
	}
	l := link.FindStringSubmatchIndex(rest)
	if l != nil {
		word, from := strings.ToLower(rest[l[2]:l[3]]), place.end+l[1]
		ok := how == "opened"
		if how == "bare" {
			date := r.dateAt(from)
			switch word {
			case "of":
				ok = date || startOf.MatchString(r.text[from:])
			case "from", "after", "following":
				ok = date || start.MatchString(r.text[from:])
			}
		}
		if ok {
			if place.Cannot == "" && firstDay.MatchString(rest[:l[1]]) {
				place.Cannot = "first_day"
			}
			r.follow(&place, from)
			return
		}
	}
	if how == "opened" {
		r.out = append(r.out, place)
	}
}

func (r *reader) dateAt(at int) bool {
	for _, d := range r.dates {
		if d.at >= at {
			return straight.MatchString(r.text[at:d.at])
		}
	}
	return false
}

// follow reads what a limit runs from, which begins at from.
func (r *reader) follow(s *spot, from int) {
	if d := r.startAfter(s, from); d != nil {
		if s.Cannot == "" && inclusive.MatchString(r.text[d.end:]) {
			s.Cannot = "first_day"
		}
		if s.Cannot == "" {
			s.start = d
		}
	}
	at := from
	for range 10 {
		if i := slices.IndexFunc(r.dates, func(d hit) bool { return d.at == at }); i >= 0 {
			s.end = r.dates[i].end // the words end with the date
			break
		}
		next := len(r.text)
		if e := wordEnd.FindStringIndex(r.text[at:]); e != nil {
			next = at + e[0]
		}
		if next == at || lastWords.MatchString(r.text[at:next]) {
			break
		}
		s.end = next
		at = next + len(r.text[next:]) - len(strings.TrimLeft(r.text[next:], " \n\t\r"))
		if at == next {
			break
		}
	}
	r.out = append(r.out, *s)
}

// startAfter returns the starting date only when the words leave no doubt.
func (r *reader) startAfter(s *spot, from int) *hit {
	a, b := r.all.around(s.at, s.end)
	if depends.MatchString(r.text[a:b]) {
		return nil
	}
	if m := sameDate.FindStringIndex(r.text[from:]); m != nil {
		if dateOf.MatchString(r.text[from+m[1]:]) {
			return nil
		}
		return r.only(a, s.at, b)
	}
	for i, d := range r.dates {
		if d.at < from {
			continue
		}
		gap := r.text[from:d.at]
		if !straight.MatchString(gap) && !paper.MatchString(gap) && !event.MatchString(gap) {
			break
		}
		return r.certain(i)
	}
	// "this agreement", when the passage says once what day it was made.
	m := thisOne.FindStringSubmatch(r.text[from:])
	if m == nil {
		return nil
	}
	made, err := regexp.Compile(`(?i)\bthis\s+` + strings.Join(strings.Fields(regexp.QuoteMeta(m[1])), `\s+`) +
		`\s*,?\s*(?:is\s+|was\s+)?(?:dated|(?:made|executed|issued|entered\s+into)(?:\s+(?:on|as\s+of))?)\s*(?:this\s+|the\s+)?$`)
	if err != nil {
		return nil
	}
	var found *hit
	for i, d := range r.dates {
		if !made.MatchString(r.text[max(0, d.at-120):d.at]) {
			continue
		}
		c := r.certain(i)
		if c == nil || found != nil && !found.day.Equal(c.day) {
			return nil
		}
		found = c
	}
	return found
}

// certain returns a date unless its year is missing or another date competes with it.
func (r *reader) certain(i int) *hit {
	d := r.dates[i]
	if d.noYear || orElse.MatchString(r.text[d.end:]) {
		return nil
	}
	if i+1 < len(r.dates) && moreDates.MatchString(r.text[d.end:r.dates[i+1].at]) {
		return nil
	}
	return &d
}

// only returns the date in a sentence (a to b) when there is just one, and it
// comes before the limit. "That date" can mean nothing else.
func (r *reader) only(a, limit, b int) *hit {
	at, n := 0, 0
	for i, d := range r.dates {
		if d.at >= a && d.end <= b {
			at = i
			n++
		}
	}
	if n != 1 || r.dates[at].end > limit {
		return nil
	}
	return r.certain(at)
}

// lastEnd says where the limit before a place ends.
func (r *reader) lastEnd(at int) int {
	end := 0
	for _, s := range r.out {
		if s.end <= at {
			end = max(end, s.end)
		}
	}
	return end
}

func (s *spot) fortnight() {
	if s.Unit == "fortnight" {
		s.Unit, s.Count = "week", 2*s.Count
	}
}

func (r *reader) hindi() {
	for _, m := range hindiBefore.FindAllStringSubmatchIndex(r.text, -1) {
		if !hindiNow.MatchString(r.text[max(0, m[0]-30):m[0]]) { // "ten days ago"
			r.readHindi(m, true)
		}
	}
	for _, m := range hindiWithin.FindAllStringSubmatchIndex(r.text, -1) {
		r.readHindi(m, false)
	}
}

func (r *reader) readHindi(m []int, before bool) {
	figure, again, second, at := r.group(m, 1), r.group(m, 2), r.group(m, 3), m[2]
	if second != "" {
		for _, d := range r.dates {
			if at >= d.at && at < d.end { // "14/03/24 से 30 दिन" is a date and then 30 days
				figure, again, second, at = second, "", "", m[6]
				break
			}
		}
	}
	if r.taken(at, m[1]) || inWord(r.text, at, m[1]) {
		return
	}
	s := spot{at: at, end: m[1], Length: Length{Count: count(figure), Before: before}}
	for _, u := range hindiUnits {
		// "साल" is a year, though "सप्ताह" begins with the same letter.
		if word := r.group(m, 5); strings.HasPrefix(word, "सा") {
			s.Unit = "year"
		} else if strings.HasPrefix(word, u.start) {
			s.Unit = u.unit
		}
	}
	s.fortnight()
	switch {
	case s.Count == 0, second != "", again != "" && count(again) != s.Count, hindiPart.MatchString(r.text[max(0, at-40):at]):
		s.Cannot = "length"
	case s.Unit == "hour":
		s.Cannot = "hours"
	case r.group(m, 4) != "":
		s.Cannot = "working_days"
	}
	a, b := r.all.around(at, m[1])
	if !depends.MatchString(r.text[a:b]) && s.Cannot == "" {
		for i, d := range r.dates {
			if d.end <= at && hindiStart.MatchString(r.text[d.end:at]) && !hindiOr.MatchString(r.text[max(0, d.at-40):d.at]) {
				s.start = r.certain(i)
			}
		}
		if s.start == nil && hindiSame.MatchString(r.text[a:at]) {
			s.start = r.only(a, at, b)
		}
	}
	if s.start != nil && s.start.at >= a {
		s.at = s.start.at
	} else {
		from := max(a, r.lastEnd(at), at-300)
		for from < at && !utf8.RuneStart(r.text[from]) {
			from++
		}
		if l := hindiLead.FindStringIndex(r.text[from:at]); l != nil {
			s.at = from + l[0]
		}
	}
	r.out = append(r.out, s)
}
