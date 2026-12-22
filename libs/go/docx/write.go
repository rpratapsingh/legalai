package docx

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// writer turns plans into Word's own marks.
type writer struct {
	*document
	id    int
	stamp string // the author and the time, as attributes
	notes *notes
}

// mark is the opening tag of an insertion or a deletion.
func (w *writer) mark(name string) string {
	w.id++
	return fmt.Sprintf(`<%s%s %sid="%d"%s`, w.prefix, name, w.prefix, w.id, w.stamp)
}

func (w *writer) el(name string) string   { return "<" + w.prefix + name + ">" }
func (w *writer) shut(name string) string { return "</" + w.prefix + name + ">" }
func (w *writer) bytes(s span) string     { return string(w.raw[s.from:s.to]) }

func (w *writer) paragraph(x *para, all *plan) (out []splice) {
	if all.drop {
		out = append(out, w.markEnd(x, "del"))
	} else if all.after != nil && !x.followed {
		// Nothing follows that could take the place of a new paragraph when it is
		// refused. So, as Word does, the old end moves to the last new paragraph, and
		// this paragraph gets a new end.
		out = append(out, w.markEnd(x, "ins"))
	}
	out = append(out, w.runs(x, all.ops)...)
	if all.after != nil {
		out = append(out, splice{x.to, x.to, w.added(x, all.after)})
	}
	return out
}

// markEnd marks the end of a paragraph as inserted or deleted.
func (w *writer) markEnd(x *para, name string) splice {
	m := w.mark(name) + "/>"
	look := w.el("rPr") + m + w.shut("rPr")
	switch {
	case x.mark.there() && x.mark.empty():
		return splice{x.mark.from, x.mark.to, look}
	case x.mark.there():
		return splice{x.mark.open, x.mark.open, m} // it must come first
	case x.props.there() && x.props.empty():
		return splice{x.props.from, x.props.to, w.el("pPr") + look + w.shut("pPr")}
	case x.props.there():
		return splice{x.props.shut, x.props.shut, look}
	}
	return splice{x.open, x.open, w.el("pPr") + look + w.shut("pPr")}
}

// added writes new paragraphs, one for each line. They look like the paragraph
// before them and go on with its list, unless that one is a heading.
func (w *writer) added(x *para, o *op) string {
	plain := x.Heading > 0 && x.followed
	look := ""
	if !plain {
		look = w.lookAtEnd(x)
	}
	lines := strings.Split(o.ins, "\n")
	open, shut := w.comment(o)
	var b strings.Builder
	for i, text := range lines {
		b.WriteString(w.el("p"))
		mark := ""
		if x.followed || i < len(lines)-1 {
			mark = w.mark("ins") + "/>"
		}
		b.WriteString(w.propsLike(x, plain, mark))
		if i == 0 {
			b.WriteString(open)
		}
		if text != "" {
			b.WriteString(w.mark("ins") + ">" + w.el("r") + look + w.content(text) + w.shut("r") + w.shut("ins"))
		}
		if i == len(lines)-1 && shut != "" {
			// The comment's mark is inserted too, so it goes when the paragraph is refused.
			b.WriteString(strings.Replace(shut, w.el("r"), w.mark("ins")+">"+w.el("r"), 1) + w.shut("ins"))
		}
		b.WriteString(w.shut("p"))
	}
	return b.String()
}

// propsLike copies the settings of a paragraph, without the end of a section.
func (w *writer) propsLike(x *para, plain bool, mark string) string {
	open, inner, end := w.el("pPr"), "", ""
	if x.props.there() && !x.props.empty() && !plain {
		open = string(w.raw[x.props.from:x.props.open])
		rest := span{x.props.open, x.props.shut}
		for _, cut := range []span{x.mark.span, x.section} { // in this order in every sound file
			if cut.to > 0 && cut.from >= rest.from {
				inner, rest.from = inner+string(w.raw[rest.from:cut.from]), cut.to
			}
		}
		inner += w.bytes(rest)
		if x.mark.there() && !x.mark.empty() {
			end = string(w.raw[x.mark.open:x.mark.shut])
		}
	}
	if mark+end != "" {
		inner += w.el("rPr") + mark + end + w.shut("rPr")
	}
	if inner == "" {
		return ""
	}
	return open + inner + w.shut("pPr")
}

// lookAtEnd is the look of the last ordinary words.
func (w *writer) lookAtEnd(x *para) string {
	for i := len(x.runs) - 1; i >= 0; i-- {
		r := x.runs[i]
		if r.fixed != NoReason {
			continue
		}
		for _, a := range r.atoms {
			if a.text != "" && a.fixed == NoReason {
				return w.bytes(r.look)
			}
		}
	}
	return ""
}

// content writes words inside a run. They are always text: never a field or a link.
func (w *writer) content(s string) string {
	var b strings.Builder
	for s != "" {
		i := strings.IndexAny(s, "\n\t")
		if i != 0 {
			part := s
			if i > 0 {
				part = s[:i]
			}
			b.WriteString(w.letters("t", part))
			s = s[len(part):]
			continue
		}
		if s[0] == '\n' {
			b.WriteString("<" + w.prefix + "br/>")
		} else {
			b.WriteString("<" + w.prefix + "tab/>")
		}
		s = s[1:]
	}
	return b.String()
}

func (w *writer) letters(name, s string) string {
	return "<" + w.prefix + name + ` xml:space="preserve">` + escape(s) + w.shut(name)
}

// comment writes the marks around the words that a comment is about.
func (w *writer) comment(o *op) (open, shut string) {
	if o.comment == "" {
		return "", ""
	}
	o.note = w.notes.add(o.comment)
	id := fmt.Sprintf(` %sid="%d"/>`, w.prefix, o.note)
	return "<" + w.prefix + "commentRangeStart" + id,
		"<" + w.prefix + "commentRangeEnd" + id + w.el("r") + "<" + w.prefix + "commentReference" + id + w.shut("r")
}

// runs writes the runs that the edits touch. The others stay as they are.
func (w *writer) runs(x *para, ops []*op) (out []splice) {
	at := 0
	for _, r := range x.runs {
		from := at
		for _, a := range r.atoms {
			at += len(a.text)
		}
		if from == at {
			continue
		}
		touched := false
		for _, o := range ops {
			if o.from == o.to {
				touched = touched || !o.before && from < o.from && o.from <= at || o.before && from <= o.from && o.from < at
			} else {
				touched = touched || o.from < at && from < o.to
			}
		}
		if touched {
			out = append(out, splice{r.from, r.to, w.run(x, r, from, ops)})
		}
	}
	return out
}

// pen writes pieces of one run, some of them deleted.
type pen struct {
	*writer
	strings.Builder
	head  string // the run's opening tag and look
	state int
	tail  string // what closes the piece that is open
}

const (
	nothing = iota
	keeps
	deletes
)

func (p *pen) set(state int) {
	if p.state == state {
		return
	}
	p.WriteString(p.tail)
	switch p.state, p.tail = state, ""; state {
	case keeps:
		p.WriteString(p.head)
		p.tail = p.shut("r")
	case deletes:
		p.WriteString(p.mark("del") + ">" + p.head)
		p.tail = p.shut("r") + p.shut("del")
	}
}

// run writes one run anew: what stays, what is deleted, and what is new.
func (w *writer) run(paragraph *para, r *run, at int, ops []*op) string {
	printer := &pen{writer: w, head: string(w.raw[r.from:r.open]) + w.bytes(r.look)}
	for _, atom := range r.atoms {
		if atom.text == "" {
			if atom.kind == remark && printer.state == deletes || printer.state == nothing {
				printer.set(keeps)
			}
			printer.WriteString(w.bytes(atom.span))
			continue
		}
		for rest := atom.text; rest != ""; {
			// The next piece ends where the atom does, or where an edit starts or ends.
			end, gone := at+len(rest), false
			for _, o := range ops {
				for _, cut := range []int{o.from, o.to} {
					if cut > at && cut < end {
						end = cut
					}
				}
			}
			for _, o := range ops {
				gone = gone || o.from <= at && at < o.to
				if o.from == at && (o.from < o.to || o.before) {
					printer.set(nothing)
					open, shut := w.comment(o)
					printer.WriteString(open)
					if o.before {
						printer.WriteString(w.inserted(paragraph, o) + shut)
					} else {
						w.notes.waiting[o] = shut
					}
				}
			}
			piece := rest[:end-at]
			if rest = rest[end-at:]; gone {
				printer.set(deletes)
			} else {
				printer.set(keeps)
			}
			switch {
			case atom.kind == letters && gone:
				printer.WriteString(w.letters("delText", piece))
			case atom.kind == letters && len(piece) < len(atom.text):
				printer.WriteString(w.letters("t", piece))
			default:
				printer.WriteString(w.bytes(atom.span))
			}
			at = end
			for _, o := range ops {
				if o.to != at || o.before {
					continue
				}
				printer.set(nothing)
				if o.from == o.to {
					open, shut := w.comment(o)
					printer.WriteString(open + w.inserted(paragraph, o) + shut)
				} else {
					printer.WriteString(w.inserted(paragraph, o) + w.notes.waiting[o])
				}
			}
		}
	}
	printer.set(nothing)
	return printer.String()
}

// inserted writes the new words with the look of the first words they replace, or
// of the letter they hang on.
func (w *writer) inserted(x *para, o *op) string {
	if o.ins == "" {
		return ""
	}
	like := o.from
	if o.from == o.to && !o.before {
		_, size := utf8.DecodeLastRuneInString(x.Text[:o.from])
		like -= size
	}
	head, at := w.el("r"), 0
	for _, r := range x.runs {
		from := at
		for _, a := range r.atoms {
			at += len(a.text)
		}
		if from <= like && like < at {
			head = string(w.raw[r.from:r.open]) + w.bytes(r.look)
			break
		}
	}
	return w.mark("ins") + ">" + head + w.content(o.ins) + w.shut("r") + w.shut("ins")
}
