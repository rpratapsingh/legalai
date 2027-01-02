package relations

import (
	"slices"
	"testing"
)

func known() *Known {
	return &Known{files: map[string]*paper{
		"reply":   {id: "reply", kind: "reply", day: "2024-04-02"},
		"notice":  {id: "notice", kind: "notice", day: "2024-03-05"},
		"invoice": {id: "invoice", kind: "invoice", numbers: []string{"INV/101"}},
		"lease":   {id: "lease", kind: "agreement", day: "2023-01-10"},
		"order":   {id: "order", kind: "purchase order", numbers: []string{"PO-7"}, day: "2024-01-01"},
	}, joined: []joined{
		{from: "reply", to: "notice", state: "exact", in: "reply", passage: "p1", quote: "We refer to your legal notice and deny what it says."},
		{from: "reply", to: "invoice", state: "unclear", in: "reply", passage: "p2", quote: "Your invoice was never sent to us."},
		{from: "reply", to: "lease", state: "dismissed", in: "reply", passage: "p3", quote: "the lease deed dated 10 January 2023"},
	}}
}

func TestAPaperThatARelationLeadsToIsHere(t *testing.T) {
	all := func(string) bool { return true }
	for _, c := range []struct {
		why, title string
		at         Place
		in         func(string) bool
		want       bool
	}{
		{"the same words", "The legal notice is not here", Place{"reply", "p1", "We refer to your legal notice"}, all, true},
		{"its own date, in other words", "Notice dated 5 March 2024", Place{"reply", "p9", "the notice dated 5 March 2024"}, all, true},
		{"another date", "Notice dated 9 March 2024", Place{"reply", "p1", "We refer to your legal notice"}, all, false},
		{"another kind in the same words", "The invoice is missing", Place{"reply", "p1", "We refer to your legal notice and deny what it says."}, all, false},
		{"two notices, and one of them is here", "Notices dated 5 March 2024 and notice dated 9 March 2024", Place{"reply", "p9", "both notices"}, all, false},
		{"in the trash", "The legal notice is not here", Place{"reply", "p1", "We refer to your legal notice"}, func(string) bool { return false }, false},
		{"only unclear", "The invoice is missing", Place{"reply", "p2", "Your invoice was never sent to us."}, all, false},
		{"a lawyer said no", "Lease deed dated 10 January 2023", Place{"reply", "p3", "the lease deed dated 10 January 2023"}, all, false},
		{"named by another file", "Notice dated 5 March 2024", Place{"order", "p1", "the notice dated 5 March 2024"}, all, false},
		{"a title that names no paper", "Something is missing", Place{"reply", "p1", "We refer to your legal notice"}, all, false},
	} {
		if got := known().Here(c.title, c.at, c.in); got != c.want {
			t.Errorf("%s: %v", c.why, got)
		}
	}
}

func TestAFileThatMayBeAMissingPaper(t *testing.T) {
	for _, c := range []struct {
		why, title string
		at         []Place
		want       []string
	}{
		{"its number, asked for by a lawyer", "Invoice No. INV/101", nil, []string{"invoice"}},
		{"its date, in the words of a file", "The purchase order is mentioned", []Place{{"reply", "p9", "under the purchase order dated 1 January 2024 and the notice dated 5 March 2024"}}, []string{"order"}},
		{"an unclear relation on the same words", "The invoice is missing", []Place{{"reply", "p2", "Your invoice was never sent to us."}}, []string{"invoice"}},
		{"another number", "Invoice No. INV/102", nil, nil},
		{"the kind alone", "An invoice", nil, nil},
		{"a date alone, of another kind", "Invoice dated 5 March 2024", nil, nil},
		{"a lawyer said these are not related", "Lease deed dated 10 January 2023", []Place{{"reply", "p3", "the lease deed dated 10 January 2023"}}, nil},
		{"the file that names it", "Reply dated 2 April 2024", []Place{{"reply", "p4", "this reply dated 2 April 2024"}}, nil},
	} {
		if got := known().MayBe(c.title, c.at); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v", c.why, got)
		}
	}
}
