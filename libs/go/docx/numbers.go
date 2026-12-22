package docx

import (
	"fmt"
	"strconv"
	"strings"
)

// style is what a paragraph style says about headings and lists. -1 is nothing.
type style struct {
	on                   string // the style it builds on
	outline, list, level int
}

// level is how one level of a list is numbered.
type level struct {
	start      int
	form, text string
}

type list struct {
	base   string // lists with one base go on counting together
	starts map[int]int
}

// document reads the main part and finds headings and the numbers Word shows.
func (p *pack) document(want func(int) bool) (*document, error) {
	raw, err := p.get(p.main)
	if err != nil {
		return nil, err
	}
	doc, err := parse(raw, want)
	if err != nil {
		return nil, err
	}
	styles, normal := map[string]*style{}, ""
	lists, bases := map[int]*list{}, map[string]map[int]*level{}
	for _, r := range p.rels {
		if r.outside || r.kind != "styles" && r.kind != "numbering" {
			continue
		}
		raw, err := p.relPart(r)
		if err != nil {
			return nil, err
		}
		if r.kind == "styles" {
			normal, err = readStyles(raw, styles)
		} else {
			err = readLists(raw, lists, bases)
		}
		if err != nil {
			return nil, err
		}
	}
	c := counter{lists: lists, bases: bases, at: map[string]*[9]int{}, begun: map[int]bool{}}
	for _, x := range doc.paras {
		name := x.style
		if name == "" {
			name = normal
		}
		for range 20 { // styles build on styles, and a hostile file may go round in a circle
			s := styles[name]
			if s == nil {
				break
			}
			for mine, theirs := range map[*int]int{&x.outline: s.outline, &x.list: s.list, &x.level: s.level} {
				if *mine < 0 {
					*mine = theirs
				}
			}
			name = s.on
		}
		if x.outline >= 0 && x.outline < 9 {
			x.Heading = x.outline + 1
		}
		if x.list > 0 && !x.markGone {
			x.inList = true
			x.ListLevel = min(max(x.level, 0), 8) + 1
			x.Label = c.next(x.list, x.ListLevel-1)
		}
	}
	return doc, nil
}

func readStyles(raw []byte, all map[string]*style) (normal string, err error) {
	var now *style
	return normal, walk(raw, func(e *event) error {
		if e.kind != opens || !e.main() {
			return nil
		}
		n, err := strconv.Atoi(e.attr("val"))
		if err != nil {
			n = -1
		}
		switch {
		case e.local == "style":
			now = &style{outline: -1, list: -1, level: -1}
			if e.attr("type") == "paragraph" {
				all[e.attr("styleId")] = now
				if d := e.attr("default"); d == "1" || d == "true" || d == "on" {
					normal = e.attr("styleId")
				}
			}
		case now == nil:
		case e.local == "name":
			if n, ok := strings.CutPrefix(strings.ToLower(e.attr("val")), "heading "); ok && len(n) == 1 && n >= "1" && n <= "9" && now.outline < 0 {
				now.outline = int(n[0] - '1')
			}
		case e.local == "basedOn":
			now.on = e.attr("val")
		case e.local == "outlineLvl":
			now.outline = n
		case e.local == "numId":
			now.list = n
		case e.local == "ilvl":
			now.level = n
		}
		return nil
	})
}

func readLists(raw []byte, lists map[int]*list, bases map[string]map[int]*level) error {
	var base map[int]*level
	var now *level
	var one *list
	at := 0
	return walk(raw, func(node *event) error {
		if node.kind != opens || !node.main() {
			return nil
		}
		n, err := strconv.Atoi(node.attr("val"))
		if err != nil || n < 0 {
			n = 0
		}
		switch node.local {
		case "abstractNum":
			base, one, now = map[int]*level{}, nil, nil
			bases[node.attr("abstractNumId")] = base
		case "num":
			one, base, now = &list{starts: map[int]int{}}, nil, nil
			if id, err := strconv.Atoi(node.attr("numId")); err == nil {
				lists[id] = one
			}
		case "abstractNumId":
			if one != nil {
				one.base = node.attr("val")
			}
		case "lvl":
			now = nil // a list that describes a level anew is rare, and its numbers are then not known
			at, err = strconv.Atoi(node.attr("ilvl"))
			if one != nil {
				one.base = ""
			} else if base != nil && err == nil && at >= 0 && at < 9 {
				now = &level{start: 1, form: "decimal"}
				base[at] = now
			}
		case "lvlOverride":
			at, _ = strconv.Atoi(node.attr("ilvl"))
		case "startOverride":
			if one != nil {
				one.starts[at] = n
			}
		case "start":
			if now != nil {
				now.start = n
			}
		case "numFmt":
			if now != nil {
				now.form = node.attr("val")
			}
		case "lvlText":
			if now != nil {
				now.text = node.attr("val")
			}
		}
		return nil
	})
}

// counter counts as Word does: a level starts again after a higher one moved on.
type counter struct {
	lists map[int]*list
	bases map[string]map[int]*level
	at    map[string]*[9]int
	begun map[int]bool
}

const notBegun = -1

func (c *counter) next(id, at int) string {
	l := c.lists[id]
	if l == nil || c.bases[l.base][at] == nil {
		return ""
	}
	levels, now := c.bases[l.base], c.at[l.base]
	if now == nil {
		now = &[9]int{notBegun, notBegun, notBegun, notBegun, notBegun, notBegun, notBegun, notBegun, notBegun}
		c.at[l.base] = now
	}
	if !c.begun[id] {
		c.begun[id] = true
		for i, n := range l.starts {
			if i >= 0 && i < 9 {
				now[i] = n - 1
			}
		}
	}
	for i := range at + 1 {
		if now[i] == notBegun && levels[i] != nil {
			if now[i] = levels[i].start; i == at {
				now[i]--
			}
		}
	}
	now[at]++
	for i := at + 1; i < 9; i++ {
		now[i] = notBegun
	}
	if levels[at].form == "bullet" {
		return "•"
	}
	label := levels[at].text
	for i := range 9 {
		mark := fmt.Sprintf("%%%d", i+1)
		if !strings.Contains(label, mark) {
			continue
		}
		n := ""
		if levels[i] != nil && i <= at {
			n = spell(now[i], levels[i].form)
		}
		if n == "" {
			return "" // better no number than a wrong one
		}
		label = strings.ReplaceAll(label, mark, n)
	}
	return Clean(label)
}

// spell writes a number as a list does. It knows the forms that contracts use.
func spell(n int, form string) string {
	if n < 0 || n > 10_000 {
		return ""
	}
	switch form {
	case "decimal":
		return strconv.Itoa(n)
	case "decimalZero":
		return fmt.Sprintf("%02d", n)
	case "lowerLetter", "upperLetter":
		if n == 0 {
			return ""
		}
		s := strings.Repeat(string(rune('a'+(n-1)%26)), (n-1)/26+1) // z, then aa, then bb
		if form == "upperLetter" {
			s = strings.ToUpper(s)
		}
		return s
	case "lowerRoman", "upperRoman":
		s := ""
		for _, r := range []struct {
			n int
			s string
		}{{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"}, {100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"}, {10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"}} {
			for n >= r.n {
				s, n = s+r.s, n-r.n
			}
		}
		if form == "upperRoman" {
			s = strings.ToUpper(s)
		}
		return s
	}
	return ""
}
