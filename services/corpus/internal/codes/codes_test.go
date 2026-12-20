package codes

import (
	"strings"
	"testing"
)

func at(s string) *Place {
	if s == "" {
		return nil
	}
	p, err := ParsePlace(s)
	if err != nil {
		panic(err)
	}
	return &p
}

func listed(numbers ...string) (out []Section) {
	for _, n := range numbers {
		out = append(out, Section{n, 1})
	}
	return out
}

func example() *Pair {
	return &Pair{
		Rule: "r", RuleSource: "s",
		Old: Code{Code: "OLD", Sections: listed("1", "2", "3", "4", "5", "6")},
		New: Code{Code: "NEW", Sections: listed("1", "2", "3", "4", "5", "6")},
		Rows: []Row{
			{Old: at("1"), New: at("1"), Kind: Same, Topic: "t"},
			{Old: at("2"), New: at("2"), Kind: Changed, Topic: "t", Note: "n"},
			{Old: at("3"), New: at("3"), Kind: Split, Topic: "t"},
			{Old: at("3"), New: at("4"), Kind: Split, Topic: "t"},
			{Old: at("4"), New: at("5(1)"), Kind: Merged, Topic: "t"},
			{Old: at("5"), New: at("5(2)"), Kind: Merged, Topic: "t", Note: "n"},
			{Old: at("6"), Kind: Dropped, Topic: "t"},
			{New: at("6"), Kind: New, Topic: "t"},
		},
	}
}

func TestCheck(t *testing.T) {
	if err := example().Check(); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		spoil func(*Pair)
		want  string
	}{
		"old section left out":    {func(p *Pair) { p.Rows = p.Rows[1:] }, "OLD section 1 has no row"},
		"new section left out":    {func(p *Pair) { p.Rows = p.Rows[:7] }, "NEW section 6 has no row"},
		"unknown old section":     {func(p *Pair) { p.Rows[0].Old = at("99") }, "OLD has no section 99"},
		"unknown new section":     {func(p *Pair) { p.Rows[0].New = at("99") }, "NEW has no section 99"},
		"half of a split":         {func(p *Pair) { p.Rows[2].Kind = Same }, `says "same", but the rows make it "split"`},
		"a merge called same":     {func(p *Pair) { p.Rows[4].Kind = Same }, `says "same", but the rows make it "merged"`},
		"changed without a note":  {func(p *Pair) { p.Rows[1].Note = "" }, `says "changed", but the rows make it "same"`},
		"same with a note":        {func(p *Pair) { p.Rows[0].Note = "n" }, `says "same", but the rows make it "changed"`},
		"dropped and mapped":      {func(p *Pair) { p.Rows[6].Old = at("1") }, "both dropped and mapped"},
		"the same row twice":      {func(p *Pair) { p.Rows = append(p.Rows, p.Rows[0]) }, "is there twice"},
		"a row about nothing":     {func(p *Pair) { p.Rows[7].New = nil }, "no section on either side"},
		"no rule for older cases": {func(p *Pair) { p.Rule = "" }, "needs the rule"},
	} {
		p := example()
		c.spoil(p)
		if err := p.Check(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func TestParsePlace(t *testing.T) {
	for in, want := range map[string]Place{"302": {"302", ""}, "376DA": {"376DA", ""}, "137(1)(b)": {"137", "(1)(b)"}} {
		if got, err := ParsePlace(in); err != nil || got != want {
			t.Errorf("%s: %+v %v", in, got, err)
		}
	}
	for _, in := range []string{"", "171-I", "s. 302", "302 ", "(1)", "1234"} {
		if _, err := ParsePlace(in); err == nil {
			t.Errorf("%q should not be a section", in)
		}
	}
}

// The files in the repository must always load.
func TestCommittedFiles(t *testing.T) {
	pairs, err := Read("../../codes")
	if err != nil {
		t.Fatal(err)
	}
	sections := map[string]int{"IPC": 575, "BNS": 358, "CRPC": 534, "BNSS": 531, "IEA": 185, "BSA": 170}
	if len(pairs) != 3 {
		t.Errorf("%d pairs, want 3", len(pairs))
	}
	for _, p := range pairs {
		for _, c := range []Code{p.Old, p.New} {
			if want, ok := sections[c.Code]; ok && len(c.Sections) != want {
				t.Errorf("%s has %d sections, want %d", c.Code, len(c.Sections), want)
			}
		}
	}
}
