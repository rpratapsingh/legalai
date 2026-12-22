package office

import (
	"fmt"
	"strings"

	"legalai.local/legalai/libs/go/docx"
)

const (
	space  = docx.Space
	styles = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:styles ` + space + `><w:docDefaults><w:rPrDefault><w:rPr><w:rFonts w:ascii="Calibri" w:hAnsi="Calibri" w:cs="Nirmala UI"/><w:sz w:val="21"/><w:szCs w:val="21"/></w:rPr></w:rPrDefault><w:pPrDefault><w:pPr><w:spacing w:after="80"/></w:pPr></w:pPrDefault></w:docDefaults>` +
		`<w:style w:type="paragraph" w:default="1" w:styleId="Normal"><w:name w:val="Normal"/></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Title"><w:name w:val="Title"/><w:basedOn w:val="Normal"/><w:rPr><w:b/><w:sz w:val="32"/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Heading1"><w:name w:val="heading 1"/><w:basedOn w:val="Normal"/><w:pPr><w:keepNext/><w:spacing w:before="280" w:after="100"/><w:outlineLvl w:val="0"/></w:pPr><w:rPr><w:b/><w:sz w:val="25"/></w:rPr></w:style>` +
		`<w:style w:type="paragraph" w:styleId="Note"><w:name w:val="Note"/><w:basedOn w:val="Normal"/><w:rPr><w:i/><w:color w:val="555555"/></w:rPr></w:style></w:styles>`
	pageWidth = 15398 // of a landscape A4 page without its margins, in twentieths of a point
)

// Word writes the report on landscape pages, with one table for each grid.
func Word(r Report) ([]byte, error) {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="yes"?><w:document ` + space + `><w:body>`)
	docx.WriteParagraph(&b, "Title", r.Title, false)
	for _, n := range r.Notes {
		docx.WriteParagraph(&b, "Note", n, false)
	}
	for _, g := range r.Grids {
		docx.WriteParagraph(&b, "Heading1", g.Name, false)
		table(&b, g)
	}
	b.WriteString(`<w:p/><w:sectPr><w:pgSz w:w="16838" w:h="11906" w:orient="landscape"/><w:pgMar w:top="720" w:right="720" w:bottom="720" w:left="720" w:header="360" w:footer="360" w:gutter="0"/></w:sectPr></w:body></w:document>`)
	return docx.Build(b.String(), styles)
}

func table(out *strings.Builder, grid Grid) {
	n := max(len(grid.Head), 1)
	widths, all := make([]int, n), 0
	for i := range widths {
		widths[i] = 1
		if len(grid.Widths) == n {
			widths[i] = grid.Widths[i]
		}
		all += widths[i]
	}
	out.WriteString(`<w:tbl><w:tblPr><w:tblW w:w="` + fmt.Sprint(pageWidth) + `" w:type="dxa"/><w:tblBorders>`)
	for _, side := range []string{"top", "left", "bottom", "right", "insideH", "insideV"} {
		out.WriteString(`<w:` + side + ` w:val="single" w:sz="4" w:space="0" w:color="BBBBBB"/>`)
	}
	out.WriteString(`</w:tblBorders><w:tblLayout w:type="fixed"/><w:tblCellMar><w:left w:w="90" w:type="dxa"/><w:right w:w="90" w:type="dxa"/></w:tblCellMar></w:tblPr><w:tblGrid>`)
	for i := range widths {
		widths[i] = widths[i] * pageWidth / all
		fmt.Fprintf(out, `<w:gridCol w:w="%d"/>`, widths[i])
	}
	out.WriteString(`</w:tblGrid>`)
	row := func(cells []Cell, head bool) {
		out.WriteString(`<w:tr><w:trPr><w:cantSplit/>`)
		if head {
			out.WriteString(`<w:tblHeader/>`)
		}
		out.WriteString(`</w:trPr>`)
		for i := range n {
			fmt.Fprintf(out, `<w:tc><w:tcPr><w:tcW w:w="%d" w:type="dxa"/>`, widths[i])
			if head {
				out.WriteString(`<w:shd w:val="clear" w:color="auto" w:fill="EDEDED"/>`)
			}
			out.WriteString(`</w:tcPr>`)
			text := ""
			if i < len(cells) {
				text = cells[i].Words()
			}
			docx.WriteParagraph(out, "", text, head)
			out.WriteString(`</w:tc>`)
		}
		out.WriteString(`</w:tr>`)
	}
	heads := make([]Cell, len(grid.Head))
	for i, h := range grid.Head {
		heads[i] = Text(h)
	}
	row(heads, true)
	for _, r := range grid.Rows {
		row(r, false)
	}
	out.WriteString(`</w:tbl>`)
}
