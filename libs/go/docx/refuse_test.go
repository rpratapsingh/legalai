package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRefusedEditsDoNotStopTheOthers(t *testing.T) {
	body := p(r("The tenant and the tenant's guest.")) + // 1
		p(r("Kept ")+`<w:ins w:id="5" w:author="Someone"><w:r><w:t>added</w:t></w:r></w:ins><w:del w:id="6" w:author="Someone"><w:r><w:delText>gone</w:delText></w:r></w:del>`) + // 2
		p(r("See ")+`<w:hyperlink r:id="rId9">`+r("our site")+`</w:hyperlink>`+r(" today.")) + // 3
		p(r("Under clause ")+`<w:r><w:fldChar w:fldCharType="begin"/></w:r><w:r><w:instrText> REF x </w:instrText></w:r><w:r><w:fldChar w:fldCharType="separate"/></w:r>`+r("4.2")+`<w:r><w:fldChar w:fldCharType="end"/></w:r>`+r(" above.")) + // 4
		p(`<w:sdt><w:sdtPr><w:dataBinding/></w:sdtPr><w:sdtContent>`+r("Bound name")+`</w:sdtContent></w:sdt>`) + // 5
		p(r("Seen ")+`<w:r><w:rPr><w:vanish/></w:rPr><w:t>unseen</w:t></w:r>`) + // 6
		p(`<w:r><w:t>Before</w:t><w:drawing/><w:t>after</w:t></w:r>`) + // 7
		p(r("किराया")) + // 8
		p(`<w:pPr><w:pPrChange w:id="7" w:author="Someone"><w:pPr/></w:pPrChange></w:pPr>`+r("Moved")) + // 9
		`<w:tbl><w:tr><w:trPr><w:ins w:id="8" w:author="Someone"/></w:trPr><w:tc>` + p(r("New row")) + `</w:tc></w:tr></w:tbl>` + // 10
		p(`<w:r><mc:AlternateContent><mc:Choice Requires="x"><w:txbxContent>`+p(r("In a box"))+`</w:txbxContent></mc:Choice><mc:Fallback><w:txbxContent>`+p(r("In a box"))+`</w:txbxContent></mc:Fallback></mc:AlternateContent></w:r>`+r("Beside it")) + // 11, 12
		p(r("Good words.")) // 13
	in := file(t, body, Part{"header1", xmlHead + `<w:hdr ` + Space + `>` + p(r("Letterhead")) + `</w:hdr>`})
	in = withRel(t, in, "header", "header1.xml", "")
	long := strings.Repeat("x", maxNew+1)
	type try struct {
		Edit
		want Reason
	}
	var edits []Edit
	var want []Refusal
	for i, c := range []try{
		{Edit{1, "tenant", "lessee", ""}, Repeated},
		{Edit{1, "landlord", "owner", ""}, NotFound},
		{Edit{1, "the tenant's guest", "a guest", ""}, NoReason},
		{Edit{1, "guest", "friend", ""}, Overlaps},
		{Edit{1, "The", "\x00", ""}, BadWords},
		{Edit{1, "The", "\xff", ""}, BadWords},
		{Edit{1, "The", long, ""}, TooLong},
		{Edit{1, "The", "A", long}, TooLong},
		{Edit{1, "The", "The", ""}, NothingToDo},
		{Edit{1, "", "", ""}, NothingToDo},
		{Edit{2, "Kept", "Held", ""}, AlreadyChanged},
		{Edit{2, "", "More", ""}, AlreadyChanged},
		{Edit{3, "our site", "evil", ""}, InLink},
		{Edit{3, "See our", "Read our", ""}, NoReason}, // only "See" changes
		{Edit{4, "4.2", "5", ""}, InField},
		{Edit{4, "clause 4.2 above", "this", ""}, InField},
		{Edit{5, "Bound", "Free", ""}, InBox},
		{Edit{6, "unseen", "x", ""}, InHidden},
		{Edit{7, "Beforeafter", "x", ""}, NotText},
		{Edit{8, "किर", "x", ""}, SplitsLetter},
		{Edit{9, "Moved", "x", ""}, AlreadyChanged},
		{Edit{10, "New", "x", ""}, AlreadyChanged},
		{Edit{11, "", "After the box", ""}, NoReason},
		{Edit{11, "", "Twice", ""}, Overlaps},
		{Edit{12, "box", "x", ""}, NotBody},
		{Edit{13, "Good", "Better", ""}, NoReason},
		{Edit{14, "Letterhead", "x", ""}, NoParagraph},
		{Edit{0, "x", "y", ""}, NoParagraph},
		{Edit{-1, "x", "y", ""}, NoParagraph},
		{Edit{1 << 40, "x", "y", ""}, NoParagraph},
	} {
		edits = append(edits, c.Edit)
		if c.want != NoReason {
			want = append(want, Refusal{i, c.want})
			if c.want.String() == "" {
				t.Errorf("%d has no words for a lawyer", c.want)
			}
		}
	}
	out, refused, err := Revise(in, edits, lawyer)
	if err != nil || !reflect.DeepEqual(refused, want) {
		t.Fatalf("error %v, got\n%v\nwant\n%v", err, refused, want)
	}
	got, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, x := range got {
		texts = append(texts, x.Text)
	}
	for _, s := range []string{"The tenant and a guest.", "Kept added", "Read our site today.", "After the box", "In a box", "Better words.", "Letterhead"} {
		if n := len(slices.DeleteFunc(slices.Clone(texts), func(x string) bool { return x != s })); n != 1 {
			t.Errorf("%q is there %d times in %q", s, n, texts)
		}
	}
	if out, refused, err := Revise(in, edits[:2], lawyer); out != nil || len(refused) != 2 || err != nil {
		t.Errorf("with nothing left to change there is no copy: %d bytes, %v, %v", len(out), refused, err)
	}
	for _, by := range []Author{{}, {Name: " \x00 ", Time: lawyer.Time}, {Name: "A"}, {Name: strings.Repeat("a", 256), Time: lawyer.Time}} {
		if _, _, err := Revise(in, edits, by); !errors.Is(err, ErrNoAuthor) {
			t.Errorf("author %.10q: %v", by.Name, err)
		}
	}
	if _, _, err := Revise(in, make([]Edit, MaxEdits+1), lawyer); !errors.Is(err, ErrTooBig) {
		t.Error("too many edits must be refused")
	}
}

// withRel adds a pointer from the document to another part.
func withRel(t testing.TB, in []byte, kind, target, mode string) []byte {
	t.Helper()
	all := parts(t, in)
	all["word/_rels/document.xml.rels"] = strings.Replace(all["word/_rels/document.xml.rels"], "</Relationships>", `<Relationship Id="rId9`+kind+`" Type="`+relSpace+kind+`" Target="`+target+`"`+mode+`/></Relationships>`, 1)
	return pack2(t, all)
}

func pack2(t testing.TB, all map[string]string) []byte {
	var list [][2]string
	for name, body := range all {
		list = append(list, [2]string{name, body})
	}
	slices.SortFunc(list, func(a, b [2]string) int { return strings.Compare(a[0], b[0]) })
	return zipped(t, list...)
}

func TestWhatAReaderLearns(t *testing.T) {
	style := func(s, more string) string { return `<w:pPr><w:pStyle w:val="` + s + `"/>` + more + `</w:pPr>` }
	num := func(id, level string) string {
		return `<w:pPr><w:numPr><w:ilvl w:val="` + level + `"/><w:numId w:val="` + id + `"/></w:numPr></w:pPr>`
	}
	in := file(t, p(style("H1", "")+r("Term"))+p(style("Sub", "")+r("Start"))+p(style("Sub", "")+r("End"))+p(num("7", "2")+r("Early end"))+p(style("H1", "")+r("Rent"))+p(style("Sub", "")+r("Amount"))+
		p(num("8", "0")+r("Restarted"))+p(style("Loop", "")+r("Round"))+p(num("77", "0")+r("No such list"))+"<w:tbl><w:tr><w:tc>"+p(r("Cell"))+"</w:tc></w:tr></w:tbl>"+
		p(`<w:pPr><w:outlineLvl w:val="9"/></w:pPr>`+r("Plain"))+p(`<w:r><w:rPr><w:vanish/></w:rPr><w:t>Secret</w:t></w:r>`)+p(`<w:r><w:rPr><w:vanish w:val="0"/></w:rPr><w:t>Open</w:t></w:r>`)+p(""),
		Part{"footnotes", xmlHead + `<w:footnotes ` + Space + `><w:footnote w:id="0">` + p("") + `</w:footnote><w:footnote w:id="1">` + p(r("A note")) + `</w:footnote></w:footnotes>`})
	got, err := Read(in)
	if err != nil {
		t.Fatal(err)
	}
	want := []Paragraph{
		{Text: "Term", Heading: 1, ListLevel: 1, Label: "1."}, {Text: "Start", Heading: 2, ListLevel: 2, Label: "1.1"}, {Text: "End", Heading: 2, ListLevel: 2, Label: "1.2"},
		{Text: "Early end", ListLevel: 3, Label: "(a)"}, {Text: "Rent", Heading: 1, ListLevel: 1, Label: "2."}, {Text: "Amount", Heading: 2, ListLevel: 2, Label: "2.1"},
		{Text: "Restarted", ListLevel: 1, Label: "5."}, {Text: "Round"}, {Text: "No such list", ListLevel: 1}, {Text: "Cell", InTable: true}, {Text: "Plain"},
		{Text: "Secret", Hidden: true}, {Text: "Open"}, {}, {Text: "A note", Place: Note}}
	for i := range want {
		want[i].Number = i + 1
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n%+v\nwant\n%+v", got, want)
	}
	for _, c := range []struct {
		n          int
		form, want string
	}{{27, "lowerLetter", "aa"}, {3, "upperLetter", "C"}, {1994, "upperRoman", "MCMXCIV"}, {4, "lowerRoman", "iv"}, {7, "decimalZero", "07"}, {3, "hindiNumbers", ""}, {1 << 30, "lowerLetter", ""}} {
		if got := spell(c.n, c.form); got != c.want {
			t.Errorf("%d as %s: %q", c.n, c.form, got)
		}
	}
}

func TestComments(t *testing.T) {
	body := p(`<w:commentRangeStart w:id="0"/>` + r("Pay now") + `<w:commentRangeEnd w:id="0"/><w:r><w:commentReference w:id="0"/></w:r>` + r(" in full"))
	edits := []Edit{{1, "now in full", "later", "First line\nsecond <b> & \"line\""}, {1, "", "New", "Why"}}
	old := xmlHead + `<x:comments xmlns:x="` + mainSpace + `"><x:comment x:id="0" x:author="Someone"><x:p/></x:comment></x:comments>`
	out, refused, err := Revise(file(t, body, Part{"comments", old}), edits, lawyer)
	if err != nil || len(refused) > 0 {
		t.Fatal(refused, err)
	}
	all := parts(t, out)
	if !strings.HasPrefix(all["word/comments.xml"], strings.TrimSuffix(old, "</x:comments>")) || strings.Count(all["word/comments.xml"], "<x:comment ") != 3 {
		t.Errorf("the old comments must stay: %s", all["word/comments.xml"])
	}
	doc := all["word/document.xml"]
	for _, id := range []string{"0", "1", "2"} {
		for _, mark := range []string{"commentRangeStart", "commentRangeEnd", "commentReference"} {
			if strings.Count(doc, `<w:`+mark+` w:id="`+id+`"/>`) != 1 {
				t.Errorf("comment %s has no single %s", id, mark)
			}
		}
	}
	if _, looks := settled(t, doc, false); strings.Contains(looks, "LOST") {
		t.Error("a paragraph lost its end")
	}

	// Without a list of comments, one is made, and Word is told about it.
	out, _, err = Revise(file(t, body), edits, lawyer)
	if err != nil {
		t.Fatal(err)
	}
	all = parts(t, out)
	if !strings.Contains(all["[Content_Types].xml"], `PartName="/word/comments.xml" ContentType="`+commentsType+`"`) || !strings.Contains(all["word/_rels/document.xml.rels"], `relationships/comments" Target="comments.xml"/>`) {
		t.Error("nothing points to the new list of comments")
	}
	n := tree(t, all["word/comments.xml"]).kid("comments")
	if len(n.kids) != 2 || n.kids[0].plain() != `First linesecond <b> & "line"` || n.kids[0].attrs[1].Value != lawyer.Name || n.kids[0].attrs[2].Value != "2026-12-20T10:00:00Z" {
		t.Errorf("the comment is wrong: %s", all["word/comments.xml"])
	}
	// Without comments nothing but the document changes.
	in := file(t, body)
	out, _, err = Revise(in, []Edit{{1, "now", "later", ""}}, lawyer)
	if err != nil {
		t.Fatal(err)
	}
	if was, now := parts(t, in), parts(t, out); len(was) != len(now) || was["[Content_Types].xml"] != now["[Content_Types].xml"] {
		t.Error("more changed than the document")
	}
}

// Other programs name things differently, and the file is still sound.
func TestOtherPrefixesAndStrictFiles(t *testing.T) {
	for name, change := range map[string]*strings.Replacer{
		"another prefix": strings.NewReplacer("<w:", "<ns0:", "</w:", "</ns0:", " w:", " ns0:", "xmlns:w=", "xmlns:ns0="),
		"strict":         strings.NewReplacer(mainSpace, strictSpace, relSpace, strictRelSpace),
	} {
		all := parts(t, file(t, p(r("Pay now."))+p(r("End."))))
		for part, body := range all {
			all[part] = change.Replace(body)
		}
		in := pack2(t, all)
		out, refused, err := Revise(in, []Edit{{1, "now", "later", "Why"}, {1, "", "More", ""}}, lawyer)
		if err != nil || len(refused) > 0 {
			t.Errorf("%s: %v %v", name, refused, err)
			continue
		}
		texts, _ := settled(t, parts(t, out)["word/document.xml"], true)
		if !slices.Equal(texts, []string{"Pay later.", "More", "End."}) {
			t.Errorf("%s: %q", name, texts)
		}
		_ = tree(t, parts(t, out)["word/comments.xml"])
	}
}

func TestHostileAndBrokenFiles(t *testing.T) {
	good := parts(t, file(t, p(r("Pay now."))))
	with := func(part, body string) []byte {
		all := map[string]string{}
		for k, v := range good {
			all[k] = v
		}
		all[part] = body
		return pack2(t, all)
	}
	doc := "word/document.xml"
	cut := pack2(t, good)
	bent := bytes.Clone(cut)
	copy(bent[len(bent)/3:], "broken broken broken")
	tooMany := [][2]string{}
	for range maxParts + 1 {
		tooMany = append(tooMany, [2]string{"a", ""})
	}
	locked := pack2(t, good)
	at := bytes.Index(locked, []byte("PK\x01\x02"))
	locked[at+8] |= 1
	for name, c := range map[string]struct {
		data []byte
		want error // nil for any
	}{
		"empty":                     {nil, ErrNotWord},
		"a PDF":                     {[]byte("%PDF-1.7"), ErrNotWord},
		"an old .doc, or locked":    {[]byte("\xd0\xcf\x11\xe0 more"), ErrNotWord},
		"cut short":                 {cut[:len(cut)/2], ErrDamaged},
		"bent":                      {bent, nil},
		"marked as locked":          {locked, ErrUnsafe},
		"too large":                 {append([]byte("PK\x03\x04"), make([]byte, MaxFile)...), ErrTooBig},
		"too many parts":            {zipped(t, tooMany...), ErrTooBig},
		"no document":               {zipped(t, [2]string{"a.txt", "x"}), ErrNotWord},
		"one part twice":            {zipped(t, [2]string{"_rels/.rels", good["_rels/.rels"]}, [2]string{doc, good[doc]}, [2]string{"word/Document.xml", good[doc]}), ErrUnsafe},
		"a name that climbs out":    {with("../evil", "x"), ErrUnsafe},
		"an absolute name":          {with("/evil", "x"), ErrUnsafe},
		"an entity":                 {with(doc, `<!DOCTYPE d [<!ENTITY a SYSTEM "file:///etc/passwd">]>`+strings.Replace(wrap(p(r("&a;"))), xmlHead, "", 1)), ErrUnsafe},
		"an unknown entity":         {with(doc, wrap(p(r("&a;")))), ErrDamaged},
		"a billion laughs in lists": {with("word/numbering.xml", `<!DOCTYPE d [<!ENTITY a "ha"><!ENTITY b "&a;&a;">]><x>&b;</x>`), ErrUnsafe},
		"too deep":                  {with(doc, wrap(strings.Repeat("<w:sdt>", maxDepth)+strings.Repeat("</w:sdt>", maxDepth))), ErrTooBig},
		"unpacks to too much":       {with(doc, wrap(p(r(strings.Repeat("a", maxPart))))), ErrTooBig},
		"an endless paragraph":      {with(doc, wrap(p(strings.Repeat(r(strings.Repeat("a", 1000)), 1100)))), ErrTooBig},
		"not closed":                {with(doc, strings.TrimSuffix(wrap(""), "</w:document>")), ErrDamaged},
		"two roots":                 {with(doc, wrap("")+"<x/>"), ErrDamaged},
		"no such prefix":            {with(doc, wrap(p("<zz:x/>"))), ErrDamaged},
		"a prefix with two faces":   {with(doc, wrap(p(`<w:r xmlns:w="urn:other"><w:t>x</w:t></w:r>`))), ErrUnsafe},
		"another kind of document":  {with(doc, `<html xmlns="urn:x"/>`), ErrNotWord},
		"not in UTF-8":              {with(doc, "\xff\xfe<\x00w\x00"), ErrDamaged},
	} {
		_, err := Read(c.data)
		if err == nil || c.want != nil && !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
		if _, _, err := Revise(c.data, []Edit{{1, "now", "later", "c"}}, lawyer); err == nil {
			t.Errorf("%s: it was edited", name)
		}
	}
	if _, err := Read(withRel(t, cut, "header", "https://evil.example/h.xml", ` TargetMode="External"`)); !errors.Is(err, ErrUnsafe) {
		t.Errorf("a header from outside: %v", err)
	}
}

// A template or a picture from outside, a macro and an embedded object are copied as
// they are, never opened, and an edit adds none.
func TestNothingActiveIsFollowedOrAdded(t *testing.T) {
	all := parts(t, file(t, p(r("Pay now."))))
	all["word/vbaProject.bin"], all["word/embeddings/oleObject1.bin"] = "macro", "object"
	all["word/settings.xml"] = `<!DOCTYPE never-read>`
	in := withRel(t, pack2(t, all), "attachedTemplate", "https://evil.example/t.dotm", ` TargetMode="External"`)
	out, refused, err := Revise(in, []Edit{{1, "now", `INCLUDETEXT "https://evil.example"`, `=cmd|' /C calc'!A0`}}, lawyer)
	if err != nil || len(refused) > 0 {
		t.Fatal(refused, err)
	}
	was, now := parts(t, in), parts(t, out)
	for part := range now {
		if was[part] == "" && part != "word/comments.xml" {
			t.Errorf("%s was added", part)
		}
	}
	if strings.Count(now["word/_rels/document.xml.rels"], "External") != 1 || strings.Contains(now["word/document.xml"], "instrText") {
		t.Error("something that Word would follow was added")
	}
}

// Parts that were not edited keep even their packed bytes.
func TestOtherPartsAreCopiedPacked(t *testing.T) {
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for name, body := range parts(t, file(t, p(r("Pay now.")))) {
		w, _ := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2020, 1, 2, 3, 4, 6, 0, time.UTC)})
		_, _ = w.Write([]byte(body))
	}
	_ = z.Close()
	out, _, err := Revise(b.Bytes(), []Edit{{1, "now", "later", ""}}, lawyer)
	if err != nil {
		t.Fatal(err)
	}
	was, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	now, _ := zip.NewReader(bytes.NewReader(out), int64(len(out)))
	for i, f := range was.File {
		if now.File[i].Name != f.Name || !now.File[i].Modified.Equal(f.Modified) || f.Name != "word/document.xml" && now.File[i].CRC32 != f.CRC32 {
			t.Errorf("%s is not as it was", f.Name)
		}
	}
}

func TestDraft(t *testing.T) {
	evil := `</w:t><w:fldSimple w:instr="DATE"/> & "x"`
	out, err := Make(Draft{Title: "Notice to pay", NotReady: "NOT READY: two facts are missing", Body: []Block{{Kind: Heading, Level: 1, Text: "Facts"}, {Kind: Numbered, Level: 0, Text: "The lease began."}, {Kind: Numbered, Level: 2, Text: evil}, {Kind: Numbered, Level: 2, Text: "किराया बाकी है।"}, {Kind: Numbered, Level: 3, Text: "Deep"}, {Kind: Numbered, Level: 1, Text: "It ended."}, {Kind: Plain, Level: 0, Text: "Yours faithfully,\nA. Invented"}}, Sources: []string{"Invented Act, section 4", "Lease, page 2"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Read(out)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, x := range got {
		lines = append(lines, strings.TrimSpace(x.Label+" "+x.Text))
	}
	want := []string{"NOT READY: two facts are missing", "Notice to pay", "Facts", "1. The lease began.", "(a) " + evil, "(b) किराया बाकी है।", "(i) Deep", "2. It ended.", "Yours faithfully,\nA. Invented", "Sources", "[1] Invented Act, section 4", "[2] Lease, page 2"}
	if !slices.Equal(lines, want) || got[2].Heading != 1 {
		t.Errorf("got\n%q\nwant\n%q", lines, want)
	}
	all := parts(t, out)
	for _, body := range all {
		_ = tree(t, body)
	}
	if strings.Contains(all["word/document.xml"], "<w:fldSimple") || !strings.Contains(all["word/document.xml"], `<w:pgSz w:w="11906" w:h="16838"/>`) {
		t.Error("words became a field, or the page is not portrait")
	}
	if out, _ = Make(Draft{Title: "Ready"}); strings.Contains(parts(t, out)["word/document.xml"], "NotReady") {
		t.Error("a finished draft says that it is not ready")
	}
	if _, err := Make(Draft{Body: []Block{{Kind: Heading, Level: 4, Text: "x"}}}); err == nil {
		t.Error("there is no fourth level")
	}
}

func TestDraftWithLooksAndBullets(t *testing.T) {
	out, err := Make(Draft{Title: "Letter", Body: []Block{{Runs: []Run{{Text: "Pay "}, {Text: "now", Bold: true, Underline: true}, {Text: " <b>", Italic: true}}}, {Kind: Bullet, Level: 1, Text: "First"}, {Kind: Bullet, Level: 2, Runs: []Run{{Text: "Deeper"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	all := parts(t, out)
	for _, body := range all {
		_ = tree(t, body)
	}
	body := all["word/document.xml"]
	for _, want := range []string{`<w:rPr><w:b/><w:u w:val="single"/></w:rPr><w:t xml:space="preserve">now</w:t>`, `<w:rPr><w:i/></w:rPr>`, `<w:pStyle w:val="Bullet1"/>`, `<w:pStyle w:val="Bullet2"/>`} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in %s", want, body)
		}
	}
	got, err := Read(out)
	if err != nil || len(got) != 4 || got[1].Text != "Pay now <b>" || got[3].Text != "Deeper" {
		t.Errorf("read again: %+v, %v", got, err)
	}
}

// Whatever a file holds, reading it ends in paragraphs or in one of our own errors.
func FuzzRead(f *testing.F) {
	f.Add(file(f, p(r("Pay now."))+"<w:tbl><w:tr><w:tc>"+p(inList+bold("x"))+"</w:tc></w:tr></w:tbl>"))
	f.Add([]byte("PK\x03\x04"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if _, err := Read(data); err != nil {
			ours(t, err)
		}
	})
}

func ours(t *testing.T, err error) {
	t.Helper()
	if !slices.Contains([]error{ErrNotWord, ErrDamaged, ErrTooBig, ErrUnsafe}, err) {
		t.Errorf("not one of our errors: %v", err)
	}
}

// Whatever a document holds, an edit is made exactly or refused. Revise checks its
// own work, so its own error shows that the engine did something wrong.
func FuzzRevise(f *testing.F) {
	for _, s := range []string{p(r("Pay now.")), p(inList+bold("Pay ")+r("now.")) + p(r("x")), p(r("a") + `<w:ins w:id="1">` + r("b") + `</w:ins>`), p(`<w:hyperlink>`+r("now")+`</w:hyperlink><w:r><w:tab/><w:br/><w:drawing/></w:r>`) + "<w:tbl><w:tr><w:tc>" + p(r("now")) + "</w:tc></w:tr></w:tbl>",
		p(`<w:r><mc:AlternateContent><mc:Choice><w:txbxContent>` + p(r("now")) + `</w:txbxContent></mc:Choice></mc:AlternateContent></w:r>` + r("now"))} {
		f.Add(s, "now", "later", 1)
		f.Add(s, "", "new\nlines", 1)
		f.Add(s, "Pay now.", "", 1)
	}
	f.Fuzz(func(t *testing.T, body, old, words string, n int) {
		all := parts(t, file(t, ""))
		all["word/document.xml"] = wrap(body)
		out, _, err := Revise(pack2(t, all), []Edit{{n, old, words, "why"}, {n, "", words, ""}, {n + 1, old, "", ""}}, lawyer)
		if err != nil {
			ours(t, err)
			return
		}
		if out != nil {
			if _, err := Read(out); err != nil {
				t.Errorf("the copy cannot be read: %v", err)
			}
		}
	})
}
