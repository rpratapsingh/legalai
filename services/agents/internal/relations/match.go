package relations

import (
	"slices"
	"strings"

	"github.com/google/uuid"

	"legalai.local/legalai/libs/go/dates"
)

// paper is a file of the matter as matching sees it.
type paper struct {
	id, name, title, summary string
	kind, day                string
	numbers, parties         []string
	unsure                   []string // lines whose figures wait for a lawyer
}

// mention is a place where one file names another paper.
type mention struct {
	id, file, passage string
	page              int
	quote, kind       string
	turned            bool
	paper, day        string
	number            string
	picked, tried     string
	unsure            bool // the quote holds a figure that waits for a lawyer
}

func (p *paper) hasNumber(n string) bool {
	return n != "" && slices.ContainsFunc(p.numbers, func(own string) bool { return plainNumber(own) == plainNumber(n) })
}

// shares counts the people of a file who are also in the other file or its quote.
// One person under two spellings counts once.
func (p *paper) shares(others []string, quote string) int {
	var met []string
	for _, mine := range p.parties {
		if (sameParty(mine, quote) || slices.ContainsFunc(others, func(o string) bool { return sameParty(mine, o) })) &&
			!slices.ContainsFunc(met, func(o string) bool { return sameParty(mine, o) }) {
			met = append(met, mine)
		}
	}
	return len(met)
}

// doubted says whether the day or number that made a file fit still waits for a
// lawyer to say how it reads.
func (p *paper) doubted(m *mention) bool {
	return slices.ContainsFunc(p.unsure, func(line string) bool {
		if m.number != "" && strings.Contains(plainNumber(line), plainNumber(m.number)) {
			return true
		}
		return m.day != "" && slices.ContainsFunc(dates.Find(line), func(d dates.Found) bool { return d.Day.Format("2006-01-02") == m.day || d.NoYear })
	})
}

const bothSides = 2 // who a paper is from and to

// match finds the file that a mention names, with plain code. exact is set only
// when one file fits and nothing about it is in doubt. Otherwise near holds the
// files worth a look, the likeliest first, and clear says that the first of them
// fits better than any other.
//
// A file fits when it has the same number or day and is that kind of paper. Nothing
// is exact on that alone: the client is in nearly every paper of a matter, so both
// sides must be the same, or the number and the day must both agree. Otherwise the
// notice to one firm would pass for the lost notice to another.
func match(said *mention, files map[string]*paper, most int) (exact *paper, near []*paper, clear bool) {
	self := files[said.file]
	var fits []*paper
	rank := map[*paper]int{}
	sure := map[*paper]bool{}
	sides := map[*paper]int{}
	var others []*paper
	for _, p := range files {
		if p.id != said.file {
			others = append(others, p)
		}
	}
	slices.SortFunc(others, func(a, b *paper) int { return strings.Compare(a.id, b.id) })
	for _, other := range others {
		kin, same := familyOf(other.kind) == familyOf(said.paper), other.kind == said.paper
		number, day := other.hasNumber(said.number), said.day != "" && other.day == said.day
		people := other.shares(self.parties, said.quote)
		otherDay := said.day != "" && other.day != "" && !day
		otherNumber := said.number != "" && len(other.numbers) > 0 && !number
		if len(self.parties) >= bothSides && len(other.parties) >= bothSides && people < said.needs() {
			continue // "your notice" came from the person this paper is written to
		}
		switch {
		case number && kin && !otherDay:
			fits = append(fits, other)
			// "No. 12" is the number of many papers, so a short one needs the day too.
			sure[other] = same && (day || people >= bothSides && len(plainNumber(said.number)) >= 4)
		case day && kin && !otherNumber:
			fits = append(fits, other)
			sure[other] = same && people >= bothSides
		}
		score := 0
		if number {
			score += 5
		}
		if day {
			score += 3
		}
		if same {
			score += 2
		} else if kin {
			score++
		}
		score += min(people, bothSides)
		sides[other] = people
		switch {
		case otherNumber && !day, otherDay && !number && !oneSlip(said.day, other.day):
			score = 0 // it is another paper
		case said.day == "" && said.number == "" && (!same || other.day != "" && self.day != "" && other.day > self.day):
			score = 0 // "your notice" names a notice that was there by then
		case !kin && !number:
			score = 0
		}
		if score >= 2 {
			rank[other], near = score, append(near, other)
		}
	}
	if len(fits) == 1 && sure[fits[0]] && !said.unsure && !fits[0].doubted(said) {
		return fits[0], nil, false
	}
	slices.SortStableFunc(near, func(a, b *paper) int { return rank[b] - rank[a] })
	clear = len(near) > 0 && slices.Contains(fits, near[0]) && sides[near[0]] >= bothSides && (len(near) == 1 || rank[near[0]] > rank[near[1]])
	return nil, near[:min(len(near), most)], clear
}

// needs is how many people the paper named must share with this file, going by the
// words: "your notice" and a reply are between the same two, and "our invoice"
// comes from one of them.
func (m *mention) needs() int {
	switch {
	case m.kind == RepliesTo || yours.MatchString(m.quote):
		return bothSides
	case ours.MatchString(m.quote):
		return 1
	}
	return 0
}

// itself says whether the words name the very file they stand in.
func itself(m *mention, p *paper) bool {
	if m.paper != p.kind {
		return false
	}
	return m.day != "" && m.day == p.day || p.hasNumber(m.number)
}

// oneSlip says whether two days differ in only one of day, month and year, as
// when one of them was typed wrongly.
func oneSlip(a, b string) bool {
	x, y := strings.Split(a, "-"), strings.Split(b, "-")
	n := 0
	for i := range min(len(x), len(y)) {
		if x[i] != y[i] {
			n++
		}
	}
	return n == 1
}

// relation is one way in which two files belong together.
type relation struct {
	from, to, kind, state string
	by                    *mention
}

func (r relation) id(matter uuid.UUID) uuid.UUID {
	return uuid.NewSHA1(space, []byte(strings.Join([]string{matter.String(), "relation", r.from, r.to, r.kind}, "|")))
}

func (r relation) rank() (n int) {
	if r.state == "exact" {
		n += 2
	}
	if r.kind != Mentions {
		n++
	}
	return n
}

// best keeps one relation for two files: an exact one before an unclear one, and
// one that says how they belong together before a mere mention.
func best(all []relation) (out []relation) {
	at := map[string]int{}
	for _, r := range all {
		key := min(r.from, r.to) + max(r.from, r.to)
		i, have := at[key]
		switch {
		case !have:
			at[key] = len(out)
			out = append(out, r)
		case r.rank() > out[i].rank():
			out[i] = r
		}
	}
	return out
}
