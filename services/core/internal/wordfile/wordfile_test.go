package wordfile

import (
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/docx"
)

func file(lines ...string) (out []*ipb.WordParagraph) {
	for i, l := range lines {
		out = append(out, &ipb.WordParagraph{Number: int32(i + 1), Text: l, Place: ipb.WordPlace_WORD_PLACE_BODY})
	}
	return out
}

func TestFind(t *testing.T) {
	all := file("1. The buyer pays.", "2.\tThe  supplier's\u00a0liability is ₹5,000 only.", "Twice said.", "Twice said.", "यह किराया है।", "Changed by someone.", "Only in the footer.")
	all[5].Changed, all[6].Place = true, ipb.WordPlace_WORD_PLACE_FOOTER
	for _, c := range []struct {
		old    string
		number int32
		exact  string
		why    ipb.WordReason
	}{
		{"The supplier's liability is ₹5,000", 2, "The  supplier's\u00a0liability is ₹5,000", 0},
		{"liability is ₹", 2, "liability is ₹", 0},
		{"2. The supplier's", 2, "2.\tThe  supplier's", 0},
		{"यह किराया है।", 5, "यह किराया है।", 0},
		{"Twice said.", 0, "", ipb.WordReason_WORD_REASON_REPEATED},
		{"buyer pays. 2. The", 0, "", ipb.WordReason_WORD_REASON_NOT_FOUND}, // runs across paragraphs
		{" ", 0, "", ipb.WordReason_WORD_REASON_NOT_FOUND},
		{"Changed by someone.", 0, "", ipb.WordReason_WORD_REASON_ALREADY_CHANGED},
		{"Only in the footer.", 0, "", ipb.WordReason_WORD_REASON_NOT_BODY},
	} {
		p, exact, why := Find(all, c.old)
		if p.GetNumber() != c.number || exact != c.exact || why != c.why {
			t.Errorf("%q: paragraph %d, %q, %v", c.old, p.GetNumber(), exact, why)
		}
		if p != nil && strings.Count(p.Text, exact) != 1 {
			t.Errorf("%q does not stand there once", exact)
		}
	}
}

func TestNewClausesComeBeforeTheSignatures(t *testing.T) {
	all := file("Agreement", "1. First.", "2.1 Second.", "Signed by the parties", "")
	if p := Last(all); p.GetNumber() != 3 {
		t.Errorf("after paragraph %d", p.GetNumber())
	}
	if p := Last(file("Agreement", "Some words.", " ")); p.GetNumber() != 2 {
		t.Errorf("without numbers, after paragraph %d", p.GetNumber())
	}
	if Last(file("", " ")) != nil {
		t.Error("an empty file has no place")
	}
}

func TestSections(t *testing.T) {
	all := file("To the tenant", "NOTICE", "Facts", "The rent is [[sum]].", "Pay it.", "secret", "Demand", strings.Repeat("क", 45000), "End")
	for _, i := range []int{1, 2, 6, 8} {
		all[i].Heading = 1
	}
	all[4].Label, all[5].Hidden = "1.", true
	got := Sections(all)
	if len(got) != 6 {
		t.Fatalf("%d sections", len(got))
	}
	if got[0] != (Section{"Opening", "To the tenant"}) || got[1] != (Section{"NOTICE: Facts", "The rent is [[sum]].\n1. Pay it."}) {
		t.Errorf("%q %q", got[0], got[1])
	}
	if got[2].Heading != "Demand" || got[3].Heading != "Demand (continued)" || got[5] != (Section{"End", "End"}) {
		t.Errorf("%q %q %q", got[2].Heading, got[3].Heading, got[5])
	}
	letters := 0
	for _, s := range got[2:5] {
		n := utf8.RuneCountInString(s.Text)
		if letters += n; n > longText {
			t.Errorf("%d letters in one section", n)
		}
	}
	if letters != 45000 {
		t.Errorf("%d letters kept", letters)
	}
	if Sections(nil) != nil {
		t.Error("nothing gives nothing")
	}
}

// What we find must be what the engine accepts, so this runs both on a real file.
func TestTheEngineAcceptsWhatWeFind(t *testing.T) {
	raw, err := docx.Make(docx.Draft{Title: "Supply agreement", Body: []docx.Block{{Text: "1. Liability  is capped at Rs. 5,000."}, {Kind: docx.Numbered, Text: "Notice is ten days."}, {Text: "Signed by both sides."}}})
	if err != nil {
		t.Fatal(err)
	}
	read := func(b []byte) (all []*ipb.WordParagraph, lines []string) {
		t.Helper()
		ps, err := docx.Read(b)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			all = append(all, &ipb.WordParagraph{Number: int32(p.Number), Text: p.Text, ListLevel: int32(p.ListLevel), Label: p.Label, Changed: p.Changed, Place: ipb.WordPlace(p.Place + 1)})
			lines = append(lines, p.Text)
		}
		return all, lines
	}
	all, _ := read(raw)
	p, exact, why := Find(all, "Liability is capped at Rs. 5,000.")
	last := Last(all)
	if p == nil || last.GetText() != "Notice is ten days." {
		t.Fatalf("found %v (%v), last %v", p, why, last)
	}
	out, refused, err := docx.Revise(raw, []docx.Edit{{Paragraph: int(p.Number), Old: exact, New: "Liability is not capped."}, {Paragraph: int(last.Number), New: "One arbitrator.\nThe goods are insured."}}, docx.Author{Name: "Asha Example", Time: time.Now()})
	if err != nil || len(refused) != 0 {
		t.Fatalf("refused %v, %v", refused, err)
	}
	if _, got := read(out); !slices.Equal(got, []string{"Supply agreement", "1. Liability is not capped.", "Notice is ten days.", "One arbitrator.", "The goods are insured.", "Signed by both sides."}) {
		t.Errorf("%q", got)
	}
}
