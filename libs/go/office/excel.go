package office

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// Excel counts days from 1900, so an older one stays text.
var firstDay = time.Date(1900, 3, 1, 0, 0, 0, 0, time.UTC)

func Excel(report Report) ([]byte, error) {
	book := excelize.NewFile()
	defer book.Close()
	if err := book.SetDocProps(&excelize.DocProperties{Title: clean(report.Title), Creator: "legalAI"}); err != nil {
		return nil, err
	}
	style := func(s excelize.Style) int {
		s.Font.Family, s.Font.Size = "Calibri", 11
		n, err := book.NewStyle(&s)
		if err != nil {
			panic(err) // the styles are ours and never change
		}
		return n
	}
	top := &excelize.Alignment{Vertical: "top", WrapText: true}
	title := style(excelize.Style{Font: &excelize.Font{Bold: true}})
	note := style(excelize.Style{Font: &excelize.Font{Italic: true}})
	head := style(excelize.Style{Font: &excelize.Font{Bold: true}, Alignment: top, Fill: excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{"EDEDED"}}, Border: []excelize.Border{{Type: "bottom", Color: "999999", Style: 1}}})
	body := style(excelize.Style{Font: &excelize.Font{}, Alignment: top})
	dayFormat := "d mmm yyyy"
	days := style(excelize.Style{Font: &excelize.Font{}, Alignment: top, CustomNumFmt: &dayFormat})
	sums := map[string]int{}
	names := map[string]bool{}
	for i, grid := range report.Grids {
		name := sheetName(grid.Name, names)
		if i == 0 {
			if err := book.SetSheetName("Sheet1", name); err != nil {
				return nil, err
			}
		} else if _, err := book.NewSheet(name); err != nil {
			return nil, err
		}
		row := 1
		put := func(col int, c Cell, style int) error {
			at, err := excelize.CoordinatesToCellName(col, row)
			if err != nil {
				return err
			}
			switch {
			case !c.Day.IsZero() && !c.Day.Before(firstDay):
				err, style = book.SetCellValue(name, at, c.Day), days
			case c.Currency != "":
				if sums[c.Currency] == 0 {
					format := `"` + symbol(c.Currency) + `"#,##0.00`
					if c.Currency == "INR" {
						format = `[>=10000000]"₹"##\,##\,##\,##0.00;[>=100000]"₹"##\,##\,##0.00;"₹"##,##0.00`
					}
					n, err := book.NewStyle(&excelize.Style{Font: &excelize.Font{Family: "Calibri", Size: 11}, Alignment: &excelize.Alignment{Vertical: "top"}, CustomNumFmt: &format})
					if err != nil {
						return err
					}
					sums[c.Currency] = n
				}
				err, style = book.SetCellFloat(name, at, c.Sum, -1, 64), sums[c.Currency]
			default:
				// Stored as a string, so "=1+1" from a document stays those four characters.
				err = book.SetCellStr(name, at, shorten(c.Words()))
			}
			if err != nil {
				return err
			}
			return book.SetCellStyle(name, at, at, style)
		}
		if i == 0 {
			if err := put(1, Text(report.Title), title); err != nil {
				return nil, err
			}
			row++
			for _, n := range report.Notes {
				if err := put(1, Text(n), note); err != nil {
					return nil, err
				}
				row++
			}
			row++
		}
		first := row
		for c, h := range grid.Head {
			if err := put(c+1, Text(h), head); err != nil {
				return nil, err
			}
			column, err := excelize.ColumnNumberToName(c + 1)
			if err != nil {
				return nil, err
			}
			width := 28.0
			if len(grid.Widths) == len(grid.Head) {
				width = float64(grid.Widths[c])
			}
			if err := book.SetColWidth(name, column, column, width); err != nil {
				return nil, err
			}
		}
		for _, cells := range grid.Rows {
			row++
			for c, x := range cells {
				if err := put(c+1, x, body); err != nil {
					return nil, err
				}
			}
		}
		last, err := excelize.CoordinatesToCellName(max(len(grid.Head), 1), row)
		if err != nil {
			return nil, err
		}
		if err := book.AutoFilter(name, fmt.Sprintf("A%d:%s", first, last), nil); err != nil {
			return nil, err
		}
		if err := book.SetPanes(name, &excelize.Panes{Freeze: true, XSplit: 1, YSplit: first, TopLeftCell: fmt.Sprintf("B%d", first+1), ActivePane: "bottomRight"}); err != nil {
			return nil, err
		}
	}
	b, err := book.WriteToBuffer()
	if err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// sheetName keeps to Excel's rules: up to 31 characters, none of these, and no
// name twice.
func sheetName(s string, used map[string]bool) string {
	s = strings.Trim(strings.Map(func(r rune) rune {
		if strings.ContainsRune(`:\/?*[]`, r) || r < 0x20 {
			return ' '
		}
		return r
	}, clean(s)), " '")
	base := []rune(s)
	if len(base) == 0 {
		base = []rune("Sheet")
	}
	for n := 1; ; n++ {
		end := ""
		if n > 1 {
			end = fmt.Sprintf(" %d", n)
		}
		name := string(base[:min(len(base), 31-len(end))]) + end
		if key := strings.ToLower(name); !used[key] {
			used[key] = true
			return name
		}
	}
}

// shorten says when a text is longer than a cell can hold, instead of cutting it
// without a word.
func shorten(s string) string {
	const most, end = 32_000, " … (cut here: too long for a cell)"
	if utf8.RuneCountInString(s) <= most {
		return s
	}
	return string([]rune(s)[:most]) + end
}
