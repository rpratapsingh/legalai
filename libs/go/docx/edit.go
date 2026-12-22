package docx

import (
	"cmp"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Edit is one change to one paragraph. With no old words, the new words become a
// paragraph of their own after it. With no new words, the old ones are deleted.
type Edit struct {
	Paragraph int
	Old, New  string
	Comment   string // the reason, shown beside the change in Word; may be empty
}

// Author is whose name the changes carry.
type Author struct {
	Name string
	Time time.Time
}

// Refusal says which edit was not made, by its place in the list, and why.
type Refusal struct {
	Edit   int
	Reason Reason
}

// ErrNoAuthor means the caller gave no name or no time to put on the changes.
var ErrNoAuthor = errors.New("docx: tracked changes need an author and a time")

// Revise makes a copy with the edits as tracked changes. An edit that cannot be
// made is refused and the others go on. With none left there is no copy.
func Revise(file []byte, edits []Edit, by Author) ([]byte, []Refusal, error) {
	by.Name = strings.Join(strings.Fields(Clean(by.Name)), " ")
	if by.Name == "" || utf8.RuneCountInString(by.Name) > maxName || by.Time.Year() < 1900 || by.Time.Year() > 9999 {
		return nil, nil, ErrNoAuthor
	}
	if len(edits) > MaxEdits {
		return nil, nil, ErrTooBig
	}
	p, err := openPackage(file)
	if err != nil {
		return nil, nil, err
	}
	named := map[int]bool{}
	for _, e := range edits {
		named[e.Paragraph] = true
	}
	d, err := p.document(func(n int) bool { return named[n] })
	if err != nil {
		return nil, nil, err
	}
	if d.prefix == "" {
		return nil, nil, ErrUnsafe // no real program writes a file that we could not mark
	}
	plans, refused := d.plan(edits)
	if len(plans) == 0 {
		return nil, refused, nil
	}
	w := &writer{document: d, id: d.lastID, stamp: fmt.Sprintf(` %sauthor="%s" %sdate="%s"`, d.prefix, escape(by.Name), d.prefix, by.Time.UTC().Format("2006-01-02T15:04:05Z"))}
	notes, err := p.openNotes(d, by)
	if err != nil {
		return nil, nil, err
	}
	w.notes = notes
	var all []splice
	for _, n := range slices.Sorted(maps.Keys(plans)) {
		all = append(all, w.paragraph(d.paras[n-1], plans[n])...)
	}
	raw, err := apply(d.raw, all)
	if err != nil {
		return nil, nil, err
	}
	if err := check(d, raw, plans); err != nil {
		return nil, nil, err
	}
	changed := map[string][]byte{p.main: raw}
	if err := notes.save(changed); err != nil {
		return nil, nil, err
	}
	out, err := p.save(changed)
	if err != nil {
		return nil, nil, err
	}
	if len(out) > MaxFile+(1<<20) {
		return nil, nil, ErrTooBig
	}
	return out, refused, nil
}

// op is an accepted edit, cut down to the words that really change.
type op struct {
	from, to int // what is deleted, as bytes of the paragraph's text
	ins      string
	comment  string
	before   bool // an insertion that hangs on the letter after it, not the one before
	note     int  // the comment's number, or -1

	oldFrom, oldTo int // what the edit named
}

// plan is what happens to one paragraph.
type plan struct {
	ops   []*op
	after *op  // a new paragraph, or several, after this one
	drop  bool // the whole paragraph goes, with its number
}

func (d *document) plan(edits []Edit) (map[int]*plan, []Refusal) {
	plans, refused := map[int]*plan{}, []Refusal{}
	for i, e := range edits {
		x, reason := d.find(e.Paragraph)
		var o *op
		if reason == NoReason {
			o, reason = x.fit(e)
		}
		if reason == NoReason {
			all := plans[e.Paragraph]
			if all == nil {
				all = &plan{}
			}
			if reason = all.add(o, e.Old == ""); reason == NoReason {
				plans[e.Paragraph] = all
			}
		}
		if reason != NoReason {
			refused = append(refused, Refusal{i, reason})
		}
	}
	for n, all := range plans {
		slices.SortFunc(all.ops, func(a, b *op) int { return cmp.Compare(a.oldFrom, b.oldFrom) })
		x, at := d.paras[n-1], 0
		for _, o := range all.ops {
			if o.from != at || o.ins != "" {
				break
			}
			at = o.to
		}
		// The end of a paragraph can go only when another follows to take its place.
		all.drop = len(all.ops) > 0 && at == len(x.Text) && x.followed && !x.solid && x.section.to == 0
	}
	return plans, refused
}

func (d *document) find(n int) (*para, Reason) {
	if n < 1 || n > len(d.paras) {
		return nil, NoParagraph
	}
	x := d.paras[n-1]
	switch {
	case x.Place != Body:
		return nil, NotBody
	case x.Changed:
		return nil, AlreadyChanged
	}
	return x, x.fixed
}

func (all *plan) add(o *op, after bool) Reason {
	if after {
		if all.after != nil {
			return Overlaps
		}
		all.after = o
		return NoReason
	}
	for _, other := range all.ops {
		if o.oldFrom < other.oldTo && other.oldFrom < o.oldTo {
			return Overlaps
		}
	}
	all.ops = append(all.ops, o)
	return NoReason
}

// fit finds the old words in the paragraph and checks that they can be changed.
func (x *para) fit(e Edit) (*op, Reason) {
	for _, s := range []string{e.New, e.Comment} {
		if !utf8.ValidString(s) {
			return nil, BadWords
		}
		if utf8.RuneCountInString(s) > maxNew {
			return nil, TooLong
		}
	}
	words := strings.ReplaceAll(e.New, "\r\n", "\n")
	if strings.ContainsFunc(words, func(r rune) bool { return !storable(r) }) {
		return nil, BadWords
	}
	change := &op{ins: words, comment: strings.TrimSpace(Clean(e.Comment)), note: -1}
	if e.Old == words {
		return nil, NothingToDo
	}
	if e.Old == "" {
		// Where nothing follows, the old end of the paragraph moves to the new one, and
		// the end of a section cannot move.
		if !x.followed && x.section.to > 0 {
			return nil, NoRoom
		}
		return change, NoReason
	}
	at := strings.Index(x.Text, e.Old)
	if at < 0 || !utf8.ValidString(e.Old) {
		return nil, NotFound
	}
	if strings.Contains(x.Text[at+1:], e.Old) {
		return nil, Repeated
	}
	change.oldFrom, change.oldTo = at, at+len(e.Old)
	head := sameWords(e.Old, words, false)
	tail := sameWords(e.Old[head:], words[head:], true)
	change.from, change.to, change.ins = change.oldFrom+head, change.oldTo-tail, words[head:len(words)-tail]
	if splits(x.Text, change.from) || splits(x.Text, change.to) {
		return nil, SplitsLetter
	}
	if change.from < change.to {
		return change, x.free(change.from, change.to)
	}
	// Only an insertion. It takes its look from the letter before it, or else from
	// the one after, and both belong to the words the edit named.
	reason := NotFound
	if change.from > change.oldFrom {
		_, size := utf8.DecodeLastRuneInString(x.Text[:change.from])
		if reason = x.free(change.from-size, change.from); reason == NoReason {
			return change, NoReason
		}
	}
	if change.from < change.oldTo {
		_, size := utf8.DecodeRuneInString(x.Text[change.from:])
		if reason = x.free(change.from, change.from+size); reason == NoReason {
			change.before = true
		}
	}
	return change, reason
}

// sameWords counts the bytes of whole words that two texts share at their start,
// or at their end, so that a change marks no more than what is new.
func sameWords(a, b string, fromEnd bool) int {
	at := func(s string, i int) byte { // the i-th byte from the side we look from
		if fromEnd {
			return s[len(s)-1-i]
		}
		return s[i]
	}
	n := 0
	for n < len(a) && n < len(b) && at(a, n) == at(b, n) {
		n++
	}
	edge := func(s string) bool { return n == len(s) || at(s, n) == ' ' || at(s, n-1) == ' ' }
	for n > 0 && !(edge(a) && edge(b)) {
		n--
	}
	return n
}

// splits is true when a cut here would part a letter from its signs, as between
// क and ि, or inside a joined letter such as क्ष.
func splits(s string, at int) bool {
	if at <= 0 || at >= len(s) {
		return false
	}
	next, _ := utf8.DecodeRuneInString(s[at:])
	if unicode.Is(unicode.M, next) || next == '\u200c' || next == '\u200d' {
		return true
	}
	last, _ := utf8.DecodeLastRuneInString(s[:at])
	return (strings.ContainsRune("\u094d\u09cd\u0a4d\u0acd\u0b4d\u0bcd\u0c4d\u0ccd\u0d4d", last) || last == '\u200d') && unicode.IsLetter(next)
}

// free says why the words from one place to another cannot be changed, if they cannot.
func (x *para) free(from, to int) Reason {
	at := 0
	for _, r := range x.runs {
		for _, a := range r.atoms {
			end := at + len(a.text)
			touched := at < to && end > from
			if end == at && a.kind == solid {
				touched = from < at && at < to
			}
			if touched && r.fixed != NoReason {
				return r.fixed
			}
			if touched && a.fixed != NoReason {
				return a.fixed
			}
			at = end
		}
	}
	return NoReason
}

// edited is the paragraph's text once every change is accepted.
func (x *para) edited(all *plan) string {
	var b strings.Builder
	at := 0
	for _, o := range all.ops {
		b.WriteString(x.Text[at:o.from] + o.ins)
		at = o.to
	}
	b.WriteString(x.Text[at:])
	return b.String()
}

// line is a paragraph's text, and whether its end goes away, so that the next
// paragraph joins it.
type line struct {
	text  string
	joins bool
}

func join(all []line) (out []string) {
	open := false
	for _, l := range all {
		if open {
			out[len(out)-1] += l.text
		} else {
			out = append(out, l.text)
		}
		open = l.joins
	}
	return out
}

// check reads the edited part again. Refusing every change must give the text as it
// was, and accepting every change must give the text that the edits ask for.
func check(d *document, raw []byte, plans map[int]*plan) error {
	now, err := parse(raw, nil)
	if err != nil {
		return errCheck
	}
	// A text box stands inside a paragraph, so its own paragraphs are compared apart.
	for _, body := range []bool{true, false} {
		var was, will, refused, accepted []line
		for i, x := range d.paras {
			if (x.Place == Body) != body {
				continue
			}
			was = append(was, line{x.before, x.markNew})
			all := plans[i+1]
			if all == nil {
				will = append(will, line{x.Text, x.markGone})
				continue
			}
			will = append(will, line{x.edited(all), all.drop})
			if all.after != nil {
				for _, s := range strings.Split(all.after.ins, "\n") {
					will = append(will, line{s, false})
				}
			}
		}
		for _, x := range now.paras {
			if (x.Place == Body) == body {
				refused = append(refused, line{x.before, x.markNew})
				accepted = append(accepted, line{x.Text, x.markGone})
			}
		}
		if !slices.Equal(join(was), join(refused)) || !slices.Equal(join(will), join(accepted)) {
			return errCheck
		}
	}
	return nil
}

func sortedKeys(m map[string][]byte) []string { return slices.Sorted(maps.Keys(m)) }
