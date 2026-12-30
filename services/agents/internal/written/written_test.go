package written

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func edit(b Block, text string) Edit {
	return Edit{ID: b.ID, Kind: b.Kind, Level: b.Level, Runs: []Run{{Text: text}}}
}

func apply(t *testing.T, before []Block, edits ...Edit) []Block {
	t.Helper()
	out, err := Apply(before, before, edits)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestWhatASaveMakesOfEachBlock(t *testing.T) {
	from := []Source{{Kind: "file", PassageID: "p", Title: "contract.pdf", Page: 2}}
	sourced := New("The loom was delivered on 3 May 2024.", "", from)
	check := New("We ask you to repair the loom at once.", "", nil)
	gap := New("Send it to [[address of the supplier]].", "", from)
	all := []Block{sourced, check, gap}
	if sourced.State != Sourced || check.State != Check || check.Note != NoSource || gap.State != Check || gap.Note != Gap || Open(all) != 2 {
		t.Fatalf("a new block: %+v", all)
	}

	bold := edit(sourced, "")
	bold.Runs, bold.Kind, bold.Level = []Run{{Text: "The loom "}, {Text: "was delivered on 3 May 2024.", Bold: true}}, "bullet", 9
	out := apply(t, all, edit(check, check.Text()), bold)
	if out[1].State != Sourced || len(out[1].Sources) != 1 || out[1].Level != 3 || len(out[1].Runs) != 2 {
		t.Errorf("another look or place keeps the sources: %+v", out[1])
	}
	if !out[0].Open() {
		t.Errorf("saving alone settles nothing: %+v", out[0])
	}

	out = apply(t, all, edit(sourced, "The loom was delivered on 4 May 2024."), edit(check, "Kindly mend it."), edit(gap, "Send it to 4 Mill Road."))
	for _, b := range out {
		if b.State != Lawyer || len(b.Sources) != 0 || b.Note != "" {
			t.Errorf("other words are the lawyer's own: %+v", b)
		}
	}

	yes := edit(check, check.Text())
	yes.Confirmed = true
	still := edit(gap, gap.Text())
	still.Confirmed = true
	pretend := edit(sourced, "The loom never worked.")
	pretend.Confirmed = true
	out = apply(t, all, yes, still, pretend)
	if out[0].Open() || !out[1].Open() || out[2].Confirmed {
		t.Errorf("only a mark without a gap can be confirmed: %+v", out)
	}
	if again := apply(t, out, edit(out[0], check.Text())); again[0].Open() {
		t.Error("a confirmed block must stay confirmed")
	}
	if again := apply(t, out, edit(out[0], "We ask you to repair the loom at once, or pay.")); again[0].State != Lawyer {
		t.Errorf("words added to a confirmed block are the lawyer's: %+v", again[0])
	}
}

func TestAMarkCannotBeMovedAway(t *testing.T) {
	check := New("The supplier admitted the fault in writing. We rely on that.", "", nil)
	fresh := func(text string) Edit { return Edit{Kind: "paragraph", Runs: []Run{{Text: text}}} }
	for name, edits := range map[string][]Edit{
		"cut and pasted":        {fresh(check.Text())},
		"split in two":          {edit(check, "The supplier admitted the fault in writing."), fresh("We rely on that.")},
		"joined to another":     {fresh("To the supplier. " + check.Text() + " Yours faithfully")},
		"with other spaces":     {edit(check, "The  supplier admitted the fault in writing. We rely on that. ")},
		"made twice by copying": {edit(check, check.Text()), edit(check, check.Text())},
	} {
		out := apply(t, []Block{check}, edits...)
		if Open(out) != len(edits) {
			t.Errorf("%s: %d of %d are still marked", name, Open(out), len(edits))
		}
		if len(out) == 2 && out[0].ID == out[1].ID {
			t.Errorf("%s: two blocks have one ID", name)
		}
	}
	if out := apply(t, []Block{check}, fresh("We rely.")); out[0].State != Lawyer {
		t.Error("a few common words are nobody's mark")
	}
}

func TestJoinedWithoutASpaceBothMarksStay(t *testing.T) {
	doubted, asked := New("The drawer meant to cheat.", "", nil), New("We ask for the whole sum.", "", nil)
	sourced := New("The cheque was returned unpaid.", "", []Source{{Kind: "file", PassageID: "p"}})
	all := []Block{doubted, asked, sourced}
	for name, text := range map[string]string{
		"two open ones":     doubted.Text() + asked.Text(),
		"open onto sourced": sourced.Text() + doubted.Text(),
	} {
		if out := apply(t, all, edit(sourced, text)); !out[0].Open() || len(out[0].Sources) != 0 {
			t.Errorf("%s: %+v", name, out[0])
		}
	}
	settled := apply(t, all, func() Edit { e := edit(doubted, doubted.Text()); e.Confirmed = true; return e }(), edit(asked, asked.Text()))
	if out := apply(t, settled, edit(doubted, doubted.Text()+asked.Text())); !out[0].Open() {
		t.Errorf("a settled block hides the mark of the one joined to it: %+v", out[0])
	}
}

func TestWordsThatComeBackHaveTheirMarksAndSources(t *testing.T) {
	doubted := New("The drawer meant to cheat.", "", nil)
	sourced := New("The cheque was returned unpaid.", "", []Source{{Kind: "file", PassageID: "p"}})
	first := []Block{doubted, sourced}
	later := func(before []Block, edits ...Edit) []Block {
		t.Helper()
		out, err := Apply(first, before, edits)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	hand := later(first, Edit{Kind: "paragraph", Runs: []Run{{Text: "Written by hand instead."}}})
	back := later(hand, edit(doubted, doubted.Text()), edit(sourced, sourced.Text()), edit(hand[0], hand[0].Text()+doubted.Text()))
	if !back[0].Open() || back[1].State != Sourced || len(back[1].Sources) != 1 || !back[2].Open() {
		t.Errorf("%+v", back)
	}
	yes := edit(doubted, doubted.Text())
	yes.Confirmed = true
	kept := later(later(first, yes), edit(doubted, "The drawer meant to cheat. We can show it."))
	if kept[0].Open() {
		t.Errorf("what was settled is asked again: %+v", kept[0])
	}
	if apart := later(kept, edit(doubted, doubted.Text())); apart[0].Open() {
		t.Errorf("a piece of settled words is asked again: %+v", apart[0])
	}
}

func TestAGapDoesNotHideAnotherWarning(t *testing.T) {
	both := New("Send it to [[address]]. The supplier admitted the fault.", "A second reader doubts this.", []Source{{Kind: "file", PassageID: "p"}})
	if both.Note != Gap+" A second reader doubts this." {
		t.Fatal(both.Note)
	}
	out := apply(t, []Block{both}, edit(both, "Send it to [[address]]."), Edit{Kind: "paragraph", Runs: []Run{{Text: "The supplier admitted the fault."}}})
	if !out[0].Open() || !out[1].Open() || out[1].Note != "A second reader doubts this." {
		t.Errorf("%+v", out)
	}
	if filled := apply(t, []Block{both}, edit(both, "Send it to 4 Mill Road. The supplier admitted the fault.")); filled[0].State != Lawyer {
		t.Errorf("%+v", filled[0])
	}
}

func TestWhatCannotBeSaved(t *testing.T) {
	good := Edit{Kind: "paragraph", Runs: []Run{{Text: "a\x00b"}, {Text: "c"}}}
	if out := apply(t, nil, good, Edit{Kind: "paragraph"}); out[0].Text() != "abc" || len(out[0].Runs) != 1 || out[1].State != Lawyer {
		t.Errorf("%+v", out)
	}
	for name, bad := range map[string][]Edit{
		"kind":  {{Kind: "script"}},
		"utf8":  {{Kind: "paragraph", Runs: []Run{{Text: "\xff"}}}},
		"long":  {{Kind: "paragraph", Runs: []Run{{Text: strings.Repeat("a", mostWords+1)}}}},
		"count": make([]Edit, mostBlocks+1),
	} {
		if _, err := Apply(nil, nil, bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	id := uuid.New()
	if out := apply(t, nil, Edit{ID: id, Kind: "heading", Runs: []Run{{Text: "Demand"}}}); out[0].ID != id || out[0].Level != 1 {
		t.Errorf("%+v", out[0])
	}
}

func TestTitle(t *testing.T) {
	for asked, want := range map[string]string{
		"Write a letter to the supplier asking for repair as a Word file": "Letter to the supplier asking for repair",
		"Please draft me an affidavit, without a template.":               "Affidavit",
		"write the reply to their notice in Word format.\nKeep it short.": "Reply to their notice",
		"as a Word file": "Document",
		"Letter to Dev Sample. It should ask for the six looms.": "Letter to Dev Sample",
	} {
		if got := Title(asked); got != want {
			t.Errorf("%q gives %q, not %q", asked, got, want)
		}
	}
	if got := Title("Write a letter " + strings.Repeat("about the loom ", 20)); len([]rune(got)) > 81 || !strings.HasSuffix(got, "…") {
		t.Errorf("%q", got)
	}
	if _, err := CleanTitle(" \n "); err == nil {
		t.Error("an empty title was taken")
	}
	if got, _ := CleanTitle(" Letter\nto Dev "); got != "Letter to Dev" {
		t.Errorf("%q", got)
	}
}
