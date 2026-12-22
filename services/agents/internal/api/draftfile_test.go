package api

import (
	"fmt"
	"strings"
	"testing"

	"legalai.local/legalai/libs/go/docx"
)

func TestDraftFile(t *testing.T) {
	from := DraftSource{Kind: "file", Title: "lease.pdf", Page: 3, Quote: "Rs. 25,000\neach month"}
	d := Draft{Title: "Rent notice", Open: 2, Sections: []DraftSection{
		{Heading: "Facts", Paragraphs: []DraftParagraph{{Kind: "template", Text: "First.\n\nSecond."}, {Kind: "sourced", Text: "The rent is Rs. 25,000.", Sources: []DraftSource{from, from}}, {Kind: "check", Text: "Owed: [[sum]]."}, {Kind: "check", Text: "Settled.", Confirmed: true, Sources: []DraftSource{{Kind: "law", Title: "A v. B", Citations: []string{"(2001) 1 SCC 1"}, Paragraph: 7}}}}},
		{Heading: "Demand"}}}
	text := func(f docx.Draft) string {
		var out []string
		for _, b := range f.Body {
			out = append(out, b.Text)
		}
		return strings.Join(out, "|")
	}
	f := draftFile(d, true)
	if got := text(f); got != "Facts|First.|Second.|The rent is Rs. 25,000. [1]|[Check this] Owed: [[sum]].|Settled. [2]|Demand|[Not written yet]" {
		t.Error(got)
	}
	if fmt.Sprint(f.Sources) != "[lease.pdf, page 3: “Rs. 25,000 each month” A v. B, (2001) 1 SCC 1, paragraph 7]" {
		t.Error(f.Sources)
	}
	if !strings.Contains(f.NotReady, "still has to settle: 2") || !strings.Contains(f.NotReady, "not written yet: 1") {
		t.Error(f.NotReady)
	}
	raw, err := docx.Make(f)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := docx.Read(raw); err != nil || !strings.HasPrefix(back[0].Text, "Draft, not ready.") {
		t.Errorf("read again: %v", err)
	}
	d.Ready = true
	if f = draftFile(d, false); f.NotReady != "" || f.Sources != nil || strings.Contains(text(f), "[1]") {
		t.Errorf("ready and without sources: %+v", f)
	}
}
