// Package office writes our own reports as Excel and Word files. Words from a
// document are always stored as text, so they can never become a formula, a
// link or a field.
package office

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Report is what a lawyer exports. Notes come first in the file, because they
// say what was and was not checked.
type Report struct {
	Title string
	Notes []string
	Grids []Grid
}

type Grid struct {
	Name   string
	Head   []string
	Widths []int // relative; the same for all when empty
	Rows   [][]Cell
}

// Cell holds text, or a day or a sum that a spreadsheet can sort and add.
type Cell struct {
	Text     string
	Day      time.Time
	Currency string // such as INR; then Sum holds the figure
	Sum      float64
}

func Text(s string) Cell { return Cell{Text: s} }

func symbol(currency string) string {
	if s, ok := map[string]string{"INR": "₹", "USD": "US$", "EUR": "€", "GBP": "£"}[currency]; ok {
		return s
	}
	return currency + " "
}

// Words is the cell as a person reads it.
func (c Cell) Words() string {
	switch {
	case !c.Day.IsZero():
		return c.Day.Format("2 January 2006")
	case c.Currency != "":
		return symbol(c.Currency) + grouped(c.Sum, c.Currency == "INR")
	}
	return clean(c.Text)
}

// grouped writes 250000 as 2,50,000 in India and 250,000 elsewhere.
func grouped(sum float64, indian bool) string {
	whole := int64(sum)
	digits := []byte(itoa(whole))
	out := []byte{}
	for i, d := range digits {
		left := len(digits) - i
		if i > 0 && (left%3 == 0 && (!indian || left == 3) || indian && left > 3 && left%2 == 1) {
			out = append(out, ',')
		}
		out = append(out, d)
	}
	if cents := int64((sum-float64(whole))*100 + 0.5); cents > 0 && cents < 100 {
		return string(out) + "." + string([]byte{byte('0' + cents/10), byte('0' + cents%10)})
	}
	return string(out)
}

func itoa(n int64) string {
	if n < 10 {
		return string([]byte{byte('0' + n)})
	}
	return itoa(n/10) + string([]byte{byte('0' + n%10)})
}

// clean drops what neither file format can hold, such as control characters that
// a scan may leave in a text.
func clean(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || r >= 0x20 && r != 0x7f && r != 0xFFFE && r != 0xFFFF {
			return r
		}
		return -1
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}
