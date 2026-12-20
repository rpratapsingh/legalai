package citator

import "sort"

// Votes counts, for each citation, the cases whose name stood beside it.
type Votes map[string]map[*Case]int

// Add counts each citation once for one judgment, however often it repeats it.
func (v Votes) Add(ms []Mention) {
	for _, m := range ms {
		if m.Key != "" && m.Case != nil {
			if v[m.Key] == nil {
				v[m.Key] = map[*Case]int{}
			}
			v[m.Key][m.Case] = 1
		}
	}
}

func (v Votes) Merge(other Votes) {
	for k, cases := range other {
		if v[k] == nil {
			v[k] = map[*Case]int{}
		}
		for c, n := range cases {
			v[k][c] += n
		}
	}
}

type Alias struct {
	Key            string
	Case           *Case
	Votes, Against int
}

// Learn takes the citations most judgments agree on, and uses them from then on.
// A court's own number for a judgment is never replaced.
func (r *Register) Learn(v Votes) (out []Alias) {
	for key, cases := range v {
		if r.byKey[key] != nil {
			continue
		}
		a, all := Alias{Key: key}, 0
		for c, n := range cases {
			all += n
			if n > a.Votes || n == a.Votes && c.ID.String() < a.Case.ID.String() {
				a.Case, a.Votes = c, n
			}
		}
		a.Against = all - a.Votes
		if a.Votes >= 2*a.Against && a.Votes > a.Against {
			out = append(out, a)
		}
	}
	for _, a := range out {
		r.byKey[a.Key] = a.Case
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}
