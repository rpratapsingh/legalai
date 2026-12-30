package docx

import (
	"archive/zip"
	"bytes"
	"errors"
	"fmt"
	"strings"
)

const (
	xmlHead   = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>`
	relsSpace = "http://schemas.openxmlformats.org/package/2006/relationships"
	partType  = "application/vnd.openxmlformats-officedocument.wordprocessingml."

	// Space declares Word's own namespace.
	Space = `xmlns:w="` + mainSpace + `"`
)

// Part is an extra part of a new file, such as "numbering".
type Part struct{ Name, Body string }

// Build puts a new file together from its document, its styles and other parts.
// Everything in it is ours: callers write words only through Paragraph.
func Build(document, styles string, more ...Part) ([]byte, error) {
	types := xmlHead + `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="` + partType + `document.main+xml"/>`
	rels := xmlHead + `<Relationships xmlns="` + relsSpace + `">`
	parts := []Part{{"styles", styles}}
	parts = append(parts, more...)
	for i, p := range parts {
		types += fmt.Sprintf(`<Override PartName="/word/%s.xml" ContentType="%s%s+xml"/>`, p.Name, partType, p.Name)
		rels += fmt.Sprintf(`<Relationship Id="rId%d" Type="%s%s" Target="%s.xml"/>`, i+1, relSpace, p.Name, p.Name)
	}
	files := []Part{{"[Content_Types].xml", types + `</Types>`},
		{"_rels/.rels", xmlHead + `<Relationships xmlns="` + relsSpace + `"><Relationship Id="rId1" Type="` + relSpace + `officeDocument" Target="word/document.xml"/></Relationships>`},
		{"word/_rels/document.xml.rels", rels + `</Relationships>`}}
	for _, p := range parts {
		files = append(files, Part{"word/" + p.Name + ".xml", p.Body})
	}
	var out bytes.Buffer
	z := zip.NewWriter(&out)
	for _, f := range append(files, Part{"word/document.xml", document}) {
		w, err := z.Create(f.Name)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write([]byte(f.Body)); err != nil {
			return nil, err
		}
	}
	if err := z.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// WriteParagraph writes one paragraph. Its words are always text, and a new line in
// them is a line break. The style is one of ours.
func WriteParagraph(b *strings.Builder, style, text string, bold bool) {
	b.WriteString(`<w:p>`)
	if style != "" {
		b.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
	}
	writeRun(b, Run{Text: text, Bold: bold})
	b.WriteString(`</w:p>`)
}

// Run is words with one look.
type Run struct {
	Text                    string
	Bold, Italic, Underline bool
}

func writeRun(b *strings.Builder, r Run) {
	b.WriteString(`<w:r>`)
	look := ""
	if r.Bold {
		look += `<w:b/>`
	}
	if r.Italic {
		look += `<w:i/>`
	}
	if r.Underline {
		look += `<w:u w:val="single"/>`
	}
	if look != "" {
		b.WriteString(`<w:rPr>` + look + `</w:rPr>`)
	}
	for i, line := range strings.Split(Clean(r.Text), "\n") {
		if i > 0 {
			b.WriteString(`<w:br/>`)
		}
		b.WriteString(`<w:t xml:space="preserve">` + escape(line) + `</w:t>`)
	}
	b.WriteString(`</w:r>`)
}

// BlockKind is what a piece of a draft is.
type BlockKind int

const (
	Plain    BlockKind = iota
	Heading            // Level 1 to 3
	Numbered           // Level 1 to 3, shown as 1. (a) (i), counting on through the draft
	Bullet             // Level 1 to 3
)

type Block struct {
	Kind  BlockKind
	Level int // 0 is the same as 1
	Text  string
	Runs  []Run // instead of Text, for words with more than one look
}

// Draft is a document that we write ourselves.
type Draft struct {
	Title    string
	NotReady string // a line in a red box at the top, saying what is still open; may be empty
	Body     []Block
	Sources  []string
}

const draftStyles = xmlHead + `<w:styles ` + Space + `><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:cs="Nirmala UI"/><w:sz w:val="22"/><w:szCs w:val="22"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="140" w:line="276" w:lineRule="auto"/></w:pPr></w:pPrDefault></w:docDefaults>` +
	`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:spacing w:after="240"/></w:pPr><w:rPr><w:b/><w:bCs/><w:sz w:val="34"/><w:szCs w:val="34"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="320" w:after="120"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:bCs/><w:sz w:val="27"/><w:szCs w:val="27"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading2"><w:name w:val="heading 2"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="240" w:after="100"/><w:outlineLvl w:val="1"/></w:pPr><w:rPr><w:b/><w:bCs/><w:sz w:val="24"/><w:szCs w:val="24"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:styleId="Heading3"><w:name w:val="heading 3"/><w:basedOn w:val="Normal"/><w:next w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="200" w:after="80"/><w:outlineLvl w:val="2"/></w:pPr><w:rPr><w:i/><w:iCs/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Numbered1"><w:name w:val="Numbered 1"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="1"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Numbered2"><w:name w:val="Numbered 2"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="1"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Numbered3"><w:name w:val="Numbered 3"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="2"/><w:numId w:val="1"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Bullet1"><w:name w:val="Bullet 1"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="3"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Bullet2"><w:name w:val="Bullet 2"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="1"/><w:numId w:val="3"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Bullet3"><w:name w:val="Bullet 3"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="2"/><w:numId w:val="3"/></w:numPr></w:pPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="Source"><w:name w:val="Source"/><w:basedOn w:val="Normal"/><w:pPr><w:numPr><w:ilvl w:val="0"/><w:numId w:val="2"/></w:numPr><w:spacing w:after="80"/></w:pPr><w:rPr><w:sz w:val="20"/><w:szCs w:val="20"/></w:rPr></w:style>` +
	`<w:style w:type="paragraph" w:customStyle="1" w:styleId="NotReady"><w:name w:val="Not Ready"/><w:basedOn w:val="Normal"/><w:pPr><w:pBdr><w:top w:val="single" w:sz="12" w:space="6" w:color="B00020"/><w:left w:val="single" w:sz="12" w:space="6" w:color="B00020"/><w:bottom w:val="single" w:sz="12" w:space="6" w:color="B00020"/><w:right w:val="single" w:sz="12" w:space="6" w:color="B00020"/></w:pBdr><w:spacing w:after="240"/></w:pPr><w:rPr><w:b/><w:bCs/><w:color w:val="B00020"/></w:rPr></w:style></w:styles>`

func draftLists() string {
	b := xmlHead + `<w:numbering ` + Space + `>`
	one := func(id int, forms, texts []string) {
		b += fmt.Sprintf(`<w:abstractNum w:abstractNumId="%d"><w:multiLevelType w:val="multilevel"/>`, id)
		for i := range forms {
			b += fmt.Sprintf(`<w:lvl w:ilvl="%d"><w:start w:val="1"/><w:numFmt w:val="%s"/><w:lvlText w:val="%s"/><w:lvlJc w:val="left"/><w:pPr><w:ind w:left="%d" w:hanging="567"/></w:pPr></w:lvl>`, i, forms[i], texts[i], 567*(i+1))
		}
		b += `</w:abstractNum>`
	}
	one(0, []string{"decimal", "lowerLetter", "lowerRoman"}, []string{"%1.", "(%2)", "(%3)"})
	one(1, []string{"decimal"}, []string{"[%1]"})
	one(2, []string{"bullet", "bullet", "bullet"}, []string{"•", "–", "•"})
	return b + `<w:num w:numId="1"><w:abstractNumId w:val="0"/></w:num><w:num w:numId="2"><w:abstractNumId w:val="1"/></w:num><w:num w:numId="3"><w:abstractNumId w:val="2"/></w:num></w:numbering>`
}

// Make writes a draft on portrait A4 pages.
func Make(d Draft) ([]byte, error) {
	var b strings.Builder
	b.WriteString(xmlHead + `<w:document ` + Space + `><w:body>`)
	if strings.TrimSpace(d.NotReady) != "" {
		WriteParagraph(&b, "NotReady", d.NotReady, false)
	}
	WriteParagraph(&b, "Title", d.Title, false)
	for _, x := range d.Body {
		style, ok := map[BlockKind]string{Plain: "", Heading: "Heading", Numbered: "Numbered", Bullet: "Bullet"}[x.Kind]
		level := max(x.Level, 1)
		if !ok || level > 3 {
			return nil, errors.New("docx: a draft has no such kind or level of paragraph")
		}
		if style != "" {
			style += fmt.Sprint(level)
		}
		if len(x.Runs) == 0 {
			WriteParagraph(&b, style, x.Text, false)
			continue
		}
		b.WriteString(`<w:p>`)
		if style != "" {
			b.WriteString(`<w:pPr><w:pStyle w:val="` + style + `"/></w:pPr>`)
		}
		for _, r := range x.Runs {
			writeRun(&b, r)
		}
		b.WriteString(`</w:p>`)
	}
	if len(d.Sources) > 0 {
		WriteParagraph(&b, "Heading1", "Sources", false)
		for _, s := range d.Sources {
			WriteParagraph(&b, "Source", s, false)
		}
	}
	b.WriteString(`<w:sectPr><w:pgSz w:w="11906" w:h="16838"/><w:pgMar w:top="1440" w:right="1440" w:bottom="1440" w:left="1440" w:header="708" w:footer="708" w:gutter="0"/></w:sectPr></w:body></w:document>`)
	return Build(b.String(), draftStyles, Part{"numbering", draftLists()})
}
