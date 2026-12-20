package office

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/xuri/excelize/v2"
)

func TestWordsOfACell(t *testing.T) {
	for want, c := range map[string]Cell{
		"₹2,50,000": {Currency: "INR", Sum: 250000}, "₹1,50,00,000": {Currency: "INR", Sum: 15000000}, "₹999": {Currency: "INR", Sum: 999}, "₹1,000.50": {Currency: "INR", Sum: 1000.5},
		"US$1,250,000": {Currency: "USD", Sum: 1250000}, "CHF 10": {Currency: "CHF", Sum: 10}, "₹0": {Currency: "INR"},
		"3 March 2020": {Day: time.Date(2020, 3, 3, 0, 0, 0, 0, time.UTC)}, "ab\nc": {Text: "a\x00b\x0b\r\nc"},
	} {
		if got := c.Words(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

var hostile = []string{`=HYPERLINK("https://evil.example","open")`, "+1+1", "-2", "@SUM(A1)", `<w:instrText>INCLUDETEXT</w:instrText> & "quotes"`, "नोटिस की तारीख"}

func report() Report {
	g := Grid{Name: "Leases: all/some?", Head: []string{"File", "Date", "Rent"}, Widths: []int{30, 15, 20}}
	for _, h := range hostile {
		g.Rows = append(g.Rows, []Cell{Text(h), {Day: time.Date(2020, 3, 3, 0, 0, 0, 0, time.UTC)}, {Currency: "INR", Sum: 250000}})
	}
	g.Rows = append(g.Rows, []Cell{Text("old"), {Day: time.Date(1850, 1, 2, 0, 0, 0, 0, time.UTC)}})
	return Report{Title: "Leases", Notes: []string{"2 of 9 answers were reviewed."}, Grids: []Grid{g, {Name: "Leases: all/some?", Head: []string{"Only"}}}}
}

func TestExcelKeepsWordsAsWords(t *testing.T) {
	raw, err := Excel(report())
	if err != nil {
		t.Fatal(err)
	}
	f, err := excelize.OpenReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sheets := f.GetSheetList()
	if len(sheets) != 2 || sheets[0] == sheets[1] || strings.ContainsAny(sheets[0], ":/?") {
		t.Fatalf("sheets %q", sheets)
	}
	rows, err := f.GetRows(sheets[0])
	if err != nil || rows[0][0] != "Leases" || rows[1][0] != "2 of 9 answers were reviewed." || rows[3][1] != "Date" {
		t.Fatalf("%q %v", rows, err)
	}
	for i, want := range hostile {
		at, _ := excelize.CoordinatesToCellName(1, i+5)
		got, _ := f.GetCellValue(sheets[0], at)
		formula, _ := f.GetCellFormula(sheets[0], at)
		if kind, _ := f.GetCellType(sheets[0], at); got != want || formula != "" || kind != excelize.CellTypeSharedString {
			t.Errorf("%s: %q, formula %q, type %v", at, got, formula, kind)
		}
	}
	if n, _ := f.GetCellValue(sheets[0], "C5", excelize.Options{RawCellValue: true}); n != "250000" {
		t.Errorf("a sum can be added up, got %q", n)
	}
	if d, _ := f.GetCellValue(sheets[0], "B5"); d != "3 Mar 2020" {
		t.Errorf("a day can be sorted, got %q", d)
	}
	if d, _ := f.GetCellValue(sheets[0], "B11"); d != "2 January 1850" {
		t.Errorf("Excel has no such day, so it stays text: %q", d)
	}
	if long := shorten(strings.Repeat("क", 40000)); !strings.Contains(long, "cut here") || len([]rune(long)) > 32767 {
		t.Error("a long text must say that it was cut")
	}
}

func TestWordIsSoundAndEscaped(t *testing.T) {
	raw, err := Word(report())
	if err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range z.File {
		r, _ := part.Open()
		d, words, fields := xml.NewDecoder(r), "", 0
		for {
			tok, err := d.Token()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatalf("%s is not sound: %v", part.Name, err)
			}
			switch x := tok.(type) {
			case xml.CharData:
				words += string(x) + "\n"
			case xml.StartElement:
				if x.Name.Local == "instrText" || x.Name.Local == "hyperlink" {
					fields++
				}
			}
		}
		if part.Name != "word/document.xml" {
			continue
		}
		for _, want := range append([]string{"2 of 9 answers were reviewed.", "₹2,50,000", "3 March 2020", "2 January 1850"}, hostile...) {
			if !strings.Contains(words, want) {
				t.Errorf("%q is missing", want)
			}
		}
		if fields != 0 {
			t.Error("words of a document became a field")
		}
	}
}
