package docx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"
)

// All names and words in these tests are invented.

const (
	someStyles = xmlHead + `<w:styles ` + Space + `><w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="H1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:numId w:val="7"/></w:numPr></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Sub"><w:basedOn w:val="H1"/><w:pPr><w:numPr><w:ilvl w:val="1"/></w:numPr><w:outlineLvl w:val="1"/></w:pPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Loop"><w:basedOn w:val="Loop"/></w:style></w:styles>`
	someLists = xmlHead + `<w:numbering ` + Space + `><w:abstractNum w:abstractNumId="3"><w:lvl w:ilvl="0"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1."/></w:lvl><w:lvl w:ilvl="1"><w:start w:val="1"/><w:numFmt w:val="decimal"/><w:lvlText w:val="%1.%2"/></w:lvl><w:lvl w:ilvl="2"><w:start w:val="1"/><w:numFmt w:val="lowerLetter"/><w:lvlText w:val="(%3)"/></w:lvl></w:abstractNum>` +
		`<w:num w:numId="7"><w:abstractNumId w:val="3"/></w:num><w:num w:numId="8"><w:abstractNumId w:val="3"/><w:lvlOverride w:ilvl="0"><w:startOverride w:val="5"/></w:lvlOverride></w:num></w:numbering>`
	manyNames   = Space + ` xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships" xmlns:mc="` + mcSpace + `" xmlns:v="urn:schemas-microsoft-com:vml" xmlns:m="http://schemas.openxmlformats.org/officeDocument/2006/math" xmlns:w14="http://schemas.microsoft.com/office/word/2010/wordml"`
	lastSection = `<w:sectPr><w:pgSz w:w="11906" w:h="16838"/></w:sectPr>`
)

func wrap(body string) string {
	return xmlHead + "\r\n<w:document " + manyNames + "><w:body>" + body + lastSection + "</w:body></w:document>"
}

func file(t testing.TB, body string, more ...Part) []byte {
	t.Helper()
	b, err := Build(wrap(body), someStyles, append([]Part{{"numbering", someLists}}, more...)...)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func zipped(t testing.TB, parts ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		w, err := z.Create(p[0])
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.WriteString(w, p[1])
	}
	_ = z.Close()
	return b.Bytes()
}

func parts(t testing.TB, file []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		out[f.Name] = string(b)
	}
	return out
}

// What follows is a second, simple reading of tracked changes that shares nothing
// with the engine: it builds the whole tree, and then does what Word's "accept all"
// and "reject all" do.
type node struct {
	name  string
	attrs []xml.Attr
	kids  []*node
	text  string
}

func tree(t testing.TB, raw string) *node {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(raw))
	top := &node{}
	open := []*node{top}
	for {
		tok, err := d.Token()
		if err == io.EOF {
			return top
		}
		if err != nil {
			t.Fatalf("the XML is not sound: %v", err)
		}
		last := open[len(open)-1]
		switch x := tok.(type) {
		case xml.StartElement:
			n := &node{name: x.Name.Local, attrs: slices.Clone(x.Attr)}
			last.kids, open = append(last.kids, n), append(open, n)
		case xml.EndElement:
			open = open[:len(open)-1]
		case xml.CharData:
			last.text += string(x)
		}
	}
}

func (n *node) kid(name string) *node {
	if n != nil {
		for _, k := range n.kids {
			if k.name == name {
				return k
			}
		}
	}
	return nil
}

// settle accepts or refuses every change under a node.
func (n *node) settle(accept bool) {
	goes, stays := "del", "ins"
	if !accept {
		goes, stays = "ins", "del"
	}
	var kids []*node
	var carried []*node // the content of a paragraph whose end is gone
	for _, k := range n.kids {
		switch k.name {
		case goes:
			continue
		case stays:
			k.settle(accept)
			kids = append(kids, k.kids...)
			continue
		case "commentRangeStart", "commentRangeEnd":
			continue
		}
		joins := k.name == "p" && k.kid("pPr").kid("rPr").kid(goes) != nil
		k.settle(accept)
		if k.name == "p" {
			content := slices.DeleteFunc(slices.Clone(k.kids), func(x *node) bool { return x.name == "pPr" })
			if joins {
				carried = append(carried, content...)
				continue
			}
			if carried != nil {
				k.kids = append(slices.DeleteFunc(k.kids, func(x *node) bool { return x.name != "pPr" }), append(carried, content...)...)
				carried = nil
			}
		}
		if k.name == "r" && len(k.kids) > 0 && k.kids[len(k.kids)-1].name == "commentReference" {
			continue
		}
		kids = append(kids, k)
	}
	if carried != nil {
		kids = append(kids, &node{name: "LOST PARAGRAPH END", kids: carried})
	}
	n.kids = kids
}

func (n *node) show(b *strings.Builder) {
	fmt.Fprintf(b, "<%s", n.name)
	for _, a := range n.attrs {
		fmt.Fprintf(b, " %s=%q", a.Name.Local, a.Value)
	}
	fmt.Fprintf(b, ">%s", n.text)
	for _, k := range n.kids {
		k.show(b)
	}
	b.WriteString("</>")
}

// looks writes every letter with how it looks, so that cutting a run in two makes no
// difference and a change of formatting does.
func (n *node) looks(b *strings.Builder) {
	switch n.name {
	case "r":
		var look strings.Builder
		if p := n.kid("rPr"); p != nil {
			p.show(&look)
		}
		for _, k := range n.kids {
			switch k.name {
			case "rPr":
			case "t", "delText":
				for _, r := range k.words() {
					fmt.Fprintf(b, "%c{%s}", r, look.String())
				}
			default:
				k.show(b)
			}
		}
		return
	case "pPr":
		// An empty setting is the same as none.
		if r := n.kid("rPr"); r != nil && len(r.kids) == 0 {
			n.kids = slices.DeleteFunc(n.kids, func(x *node) bool { return x == r })
		}
		if len(n.kids) > 0 {
			n.show(b)
		}
		return
	}
	fmt.Fprintf(b, "\n<%s>", n.name)
	for _, k := range n.kids {
		k.looks(b)
	}
	b.WriteString("</>")
}

// words leaves out spaces at the ends unless the file says that they count.
func (n *node) words() string {
	for _, a := range n.attrs {
		if a.Name.Local == "space" && a.Value == "preserve" {
			return n.text
		}
	}
	return strings.Trim(n.text, " ")
}

func (n *node) texts(out *[]string) {
	if n.name == "p" {
		*out = append(*out, n.plain())
		return
	}
	for _, k := range n.kids {
		k.texts(out)
	}
}

func (n *node) plain() string {
	switch n.name {
	case "t", "delText":
		return n.words()
	case "tab":
		return "\t"
	case "br":
		return "\n"
	case "pPr":
		return ""
	}
	s := ""
	for _, k := range n.kids {
		s += k.plain()
	}
	return s
}

func settled(t testing.TB, raw string, accept bool) (texts []string, looks string) {
	t.Helper()
	n := tree(t, raw)
	n.settle(accept)
	n.texts(&texts)
	var b strings.Builder
	n.looks(&b)
	return texts, b.String()
}

var lawyer = Author{Name: `A. Invented & "Co" <x>`, Time: time.Date(2026, 12, 20, 15, 30, 0, 0, time.FixedZone("IST", 19800))}

func p(inside string) string { return "<w:p>" + inside + "</w:p>" }
func r(text string) string   { return `<w:r><w:t xml:space="preserve">` + text + `</w:t></w:r>` }
func bold(text string) string {
	return `<w:r w:rsidR="00AB12CD"><w:rPr><w:b/></w:rPr><w:t xml:space="preserve">` + text + `</w:t></w:r>`
}

const inList = `<w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="7"/></w:numPr></w:pPr>`

func TestAcceptGivesTheNewTextAndRejectTheOld(t *testing.T) {
	for name, c := range map[string]struct {
		body  string
		edits []Edit
		want  []string
		looks string // must be among the letters of the accepted text, with their look
	}{
		"one word": {p(r("The tenant pays rent monthly.")), []Edit{{1, "monthly", "weekly", "Agreed on the call."}}, []string{"The tenant pays rent weekly."}, ""},
		"inside bold": {p(r("The ") + bold("Leased Premises") + r(" are in Pune.")), []Edit{{1, "Leased", "Rented", ""}}, []string{"The Rented Premises are in Pune."},
			"R{<rPr><b></></>}e{<rPr><b></></>}"},
		"words over split runs": {p(`<w:r w:rsidR="1"><w:t>The ten</w:t></w:r><w:proofErr w:type="spellStart"/>` + r("ant pays the ") + `` + bold("ren") + `<w:bookmarkStart w:id="4" w:name="x"/>` + bold("t") + `<w:bookmarkEnd w:id="4"/>` + r(" in full.")),
			[]Edit{{1, "tenant", "lessee", ""}, {1, "rent in full", "fee in two parts", "c"}}, []string{"The lessee pays the fee in two parts."}, "f{<rPr><b></></>}"},
		"many edits in one run": {p(r("one two three four five")), []Edit{{1, "five", "5", ""}, {1, "one", "1", "c"}, {1, "three", "", ""}, {1, " four", " 4", ""}}, []string{"1 two  4 5"}, ""},
		"edits side by side":    {p(r("abcdef")), []Edit{{1, "abc", "ABC", "x"}, {1, "def", "DEF", "y"}}, []string{"ABCDEF"}, ""},
		"only the new words are marked": {p(r("Pay within ") + bold("thirty") + r(" days of the notice.")), []Edit{{1, "within thirty days of the notice", "within thirty working days of the written notice", ""}},
			[]string{"Pay within thirty working days of the written notice."}, "y{<rPr><b></></>}"},
		"add at the end":                        {p(r("Pay on time")), []Edit{{1, "Pay on time", "Pay on time and in full", ""}}, []string{"Pay on time and in full"}, ""},
		"add at the start":                      {p(bold("Pay") + r(" on time")), []Edit{{1, "Pay", "Please Pay", ""}}, []string{"Please Pay on time"}, "s{<rPr><b></></>}e{<rPr><b></></>}"},
		"tabs and line breaks":                  {p(`<w:r><w:t>Rent</w:t><w:tab/><w:t>10</w:t><w:br/><w:t>Fee</w:t><w:tab/><w:t>2</w:t></w:r>`), []Edit{{1, "10\nFee\t2", "12\nFee\t3\nTax\t1", ""}}, []string{"Rent\t12\nFee\t3\nTax\t1"}, ""},
		"delete a clause":                       {p(r("First.")) + p(inList+r("Second.")) + p(r("Third.")), []Edit{{2, "Second.", "", "Not needed"}}, []string{"First.", "Third."}, ""},
		"delete the last clause before a table": {p(r("First.")) + "<w:tbl><w:tr><w:tc>" + p(r("Cell")) + "</w:tc></w:tr></w:tbl>" + p(""), []Edit{{1, "First.", "", ""}, {2, "Cell", "", ""}}, []string{"", "", ""}, ""},
		"in a table": {"<w:tbl><w:tr><w:tc>" + p(r("Rent")) + "</w:tc><w:tc>" + p(bold("100")) + "</w:tc></w:tr></w:tbl>" + p(r("End")), []Edit{{2, "100", "120", ""}, {1, "Rent", "Monthly rent", ""}, {2, "", "plus tax", ""}},
			[]string{"Monthly rent", "120", "plus tax", "End"}, "p{<rPr><b></></>}"},
		"in a list, with a new clause": {p(inList+r("The first.")) + p(inList+r("The second.")), []Edit{{1, "", "A new one.\nAnd another.", "As agreed."}, {2, "second", "fourth", ""}, {2, "", "The last.\nOr not.", ""}},
			[]string{"The first.", "A new one.", "And another.", "The fourth.", "The last.", "Or not."}, ""},
		"replace a clause with a new paragraph":     {p(r("Old clause.")) + p(r("Next.")), []Edit{{1, "Old clause.", "", ""}, {1, "", "New clause.", "c"}}, []string{"New clause.", "Next."}, ""},
		"after a heading":                           {p(`<w:pPr><w:pStyle w:val="H1"/></w:pPr>`+bold("Term")) + p(r("One year.")), []Edit{{1, "", "This clause is new.", ""}}, []string{"Term", "This clause is new.", "One year."}, "T{<rPr><b></></>}"},
		"Hindi":                                     {p(bold("किरायेदार") + r(" हर महीने किराया देगा और सूचना देगा।")), []Edit{{1, "हर महीने", "हर तीन महीने में", "क्योंकि"}, {1, "किरायेदार", "पट्टेदार", ""}}, []string{"पट्टेदार हर तीन महीने में किराया देगा और सूचना देगा।"}, "प{<rPr><b></></>}"},
		"escaped words":                             {p(r("A &amp; B &lt;Ltd&gt; &#x2014; &quot;Co&quot;")), []Edit{{1, `B <Ltd> — "Co"`, `C & <w:fldSimple w:instr="DATE"/> ]]>`, "a < b & c"}}, []string{`A & C & <w:fldSimple w:instr="DATE"/> ]]>`}, ""},
		"spaces that do not count":                  {p(`<w:r><w:t> Rent </w:t></w:r>` + r(" due")), []Edit{{1, "Rent", "Fee", ""}}, []string{"Fee due"}, ""},
		"near a picture, a note and an old comment": {p(`<w:r><w:t>See</w:t><w:drawing/><w:t xml:space="preserve"> the plan</w:t><w:lastRenderedPageBreak/><w:t xml:space="preserve"> here</w:t></w:r><w:r><w:footnoteReference w:id="2"/></w:r>`), []Edit{{1, " the plan here", " it", ""}}, []string{"See it"}, ""},
		"in a free form field":                      {p(`<w:sdt><w:sdtPr><w:alias w:val="Name"/><w:id w:val="99"/><w:lock w:val="sdtLocked"/></w:sdtPr><w:sdtContent>` + r("the tenant") + `</w:sdtContent></w:sdt>` + r(" signs")), []Edit{{1, "tenant signs", "lessee agrees", ""}}, []string{"the lessee agrees"}, ""},
		"the end of a section":                      {p(`<w:pPr><w:jc w:val="both"/><w:rPr><w:i/></w:rPr><w:sectPr/></w:pPr>`+r("Part one.")) + p(r("Part two.")), []Edit{{1, "", "More.", ""}, {1, "Part one.", "", ""}}, []string{"", "More.", "Part two."}, ""},
		"an empty look for the end":                 {p(`<w:pPr><w:rPr/></w:pPr>`+r("x")) + p(`<w:pPr/>`+r("y")), []Edit{{1, "x", "", ""}, {2, "", "z", ""}}, []string{"y", "z"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			in := file(t, c.body)
			out, refused, err := Revise(in, c.edits, lawyer)
			if err != nil || len(refused) > 0 {
				t.Fatalf("refused %v, error %v", refused, err)
			}
			was, now := parts(t, in), parts(t, out)
			before, after := was["word/document.xml"], now["word/document.xml"]
			_, oldLooks := settled(t, before, true)
			if _, got := settled(t, after, false); got != oldLooks {
				t.Errorf("rejecting everything does not give the original:\n%s\nwant\n%s", got, oldLooks)
			}
			texts, looks := settled(t, after, true)
			if !slices.Equal(texts, c.want) {
				t.Errorf("accepting everything gives\n%q\nwant\n%q", texts, c.want)
			}
			if !strings.Contains(looks, c.looks) {
				t.Errorf("the look of the words around is lost:\n%s", looks)
			}
			if strings.Contains(looks, "fldSimple>") || strings.Contains(looks, "hyperlink>") {
				t.Error("words became a field or a link")
			}
			for part, body := range was {
				if part != "word/document.xml" && part != "[Content_Types].xml" && part != "word/_rels/document.xml.rels" && now[part] != body {
					t.Errorf("%s changed", part)
				}
			}
			if !strings.HasSuffix(after, lastSection+"</w:body></w:document>") || !strings.HasPrefix(after, before[:strings.Index(before, "<w:body>")]) {
				t.Error("the rest of the document changed")
			}
			again, _, err := Revise(in, c.edits, lawyer)
			if err != nil || !bytes.Equal(again, out) {
				t.Error("the same edits must give the same file")
			}
		})
	}
}
