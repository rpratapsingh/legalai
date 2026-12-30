package docx

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Writes three files to open in real Word, with invented text:
// WORD_SAMPLES=$PWD/data/word-samples go test -run TestSamples ./libs/go/docx
func TestSamples(t *testing.T) {
	var b strings.Builder
	b.WriteString(xmlHead + `<w:document ` + Space + `><w:body>`)
	for _, x := range [][2]string{{"Title", "Lease of invented premises"}, {"Heading1", "Parties"}, {"", "This lease is between Invented Homes LLP, the owner, and A. Invented, the tenant."}, {"Heading1", "Terms"}} {
		WriteParagraph(&b, x[0], x[1], false)
	}
	numbered := func(level, inside string) string {
		return `<w:p><w:pPr><w:pStyle w:val="Numbered` + level + `"/></w:pPr>` + inside + `</w:p>`
	}
	b.WriteString(numbered("1", r("The tenant pays the ")+bold("Monthly Rent")+r(" within thirty ")+r("days of the invoice.")) +
		numbered("2", r("Late rent carries interest at 24% a year.")) + numbered("2", r("The owner may enter the premises at any time.")) +
		numbered("1", r("Either side may end this lease on sixty days notice.")) + numbered("1", r("किरायेदार हर महीने की पाँच तारीख तक किराया देगा।")))
	cell := func(s string) string {
		return `<w:tc><w:tcPr><w:tcW w:w="4500" w:type="dxa"/></w:tcPr><w:p>` + s + `</w:p></w:tc>`
	}
	b.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="9000" w:type="dxa"/><w:tblBorders><w:top w:val="single" w:sz="4"/><w:left w:val="single" w:sz="4"/><w:bottom w:val="single" w:sz="4"/><w:right w:val="single" w:sz="4"/><w:insideH w:val="single" w:sz="4"/><w:insideV w:val="single" w:sz="4"/></w:tblBorders></w:tblPr><w:tblGrid><w:gridCol w:w="4500"/><w:gridCol w:w="4500"/></w:tblGrid>` +
		`<w:tr>` + cell(strings.ReplaceAll(bold("Item"), ` w:rsidR="00AB12CD"`, "")) + cell(strings.ReplaceAll(bold("Sum"), ` w:rsidR="00AB12CD"`, "")) + `</w:tr><w:tr>` + cell(r("Monthly rent")) + cell(r("₹50,000")) + `</w:tr></w:tbl>`)
	WriteParagraph(&b, "", "Signed by both sides.", false)
	b.WriteString(lastSection + `</w:body></w:document>`)
	original, err := Build(b.String(), draftStyles, Part{"numbering", draftLists()})
	if err != nil {
		t.Fatal(err)
	}
	edited, refused, err := Revise(original, []Edit{
		{5, "Monthly Rent within thirty days", "Monthly Rent within fifteen working days", "Thirty days is longer than the firm's usual position."},
		{6, "24%", "12%", "The rate is high for a home."},
		{7, "The owner may enter the premises at any time.", "", "This clause goes. The next one should move up."},
		{8, "sixty days notice", "sixty days' written notice", ""},
		{8, "", "The owner returns the deposit within one month of the end.", "A new clause: nothing covered the deposit."},
		{9, "पाँच", "दस", "तारीख बदली गई।"},
		{13, "₹50,000", "₹45,000", "As agreed."},
		{14, "", "Two witnesses sign below.", ""},
	}, lawyer)
	if err != nil || len(refused) > 0 {
		t.Fatal(refused, err)
	}
	draft, err := Make(Draft{Title: "Notice to pay rent", NotReady: "NOT READY: the date of the lease is missing, and no lawyer has checked this draft.",
		Body:    []Block{{Kind: Heading, Level: 1, Text: "Facts"}, {Kind: Numbered, Level: 1, Text: "A. Invented rents a home from Invented Homes LLP."}, {Kind: Numbered, Level: 2, Text: "The rent is ₹50,000 a month."}, {Kind: Numbered, Level: 2, Text: "Rent for two months is unpaid."}, {Kind: Numbered, Level: 3, Text: "Both months are in the owner's list."}, {Kind: Numbered, Level: 1, Text: "किरायेदार को दो बार याद दिलाया गया।"}, {Kind: Heading, Level: 2, Text: "What we ask"}, {Kind: Plain, Level: 0, Text: "Please pay ₹1,00,000 within fifteen days."}, {Kind: Plain, Level: 0, Text: "Yours faithfully,\nFor Invented Homes LLP"}},
		Sources: []string{"Invented lease, clause 1", "Invented Rent Act, section 4"}})
	if err != nil {
		t.Fatal(err)
	}
	dir := os.Getenv("WORD_SAMPLES")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{"1-lease-original.docx": original, "2-lease-with-tracked-changes.docx": edited, "3-draft-not-ready.docx": draft} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
