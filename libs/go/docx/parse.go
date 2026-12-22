package docx

import (
	"strconv"
	"strings"
)

// Reason says why an edit was refused.
// The numbers are part of the contract in ingest/v1/word.proto.
type Reason int

const (
	NoReason Reason = iota
	NoParagraph
	NotFound
	Repeated
	Overlaps
	AlreadyChanged
	NotBody
	InLink
	InField
	InBox
	InHidden
	NotText
	SplitsLetter
	BadWords
	TooLong
	NothingToDo
	NoRoom
)

// String is for a lawyer to read. It never quotes the document.
func (r Reason) String() string {
	return map[Reason]string{
		NoReason:       "",
		NoParagraph:    "There is no paragraph with this number.",
		NotFound:       "The old words are not in this paragraph.",
		Repeated:       "The old words are in this paragraph more than once. Give more of the words around them.",
		Overlaps:       "Another edit already changes the same words.",
		AlreadyChanged: "This paragraph already holds tracked changes. Accept or reject them in Word first.",
		NotBody:        "Only the body of the document can be edited, not headers, footers, notes or text boxes.",
		InLink:         "The words are part of a link.",
		InField:        "The words are filled in by Word itself, such as a cross-reference or a table of contents.",
		InBox:          "The words are in a form field that is locked or filled in by a program.",
		InHidden:       "The words are hidden in Word.",
		NotText:        "There is a picture, a note or something else that is not text between the words.",
		SplitsLetter:   "The edit would cut a letter apart.",
		BadWords:       "The new words hold characters that a Word file cannot store.",
		TooLong:        "The new words or the comment are too long.",
		NothingToDo:    "The edit changes nothing.",
		NoRoom:         "A new paragraph cannot be put here.",
	}[r]
}

type span struct{ from, to int }

// atom is one thing inside a run. Only text takes up room in the paragraph.
type atom struct {
	span
	kind  atomKind
	text  string
	fixed Reason // why it cannot be edited
}

type atomKind int

const (
	letters atomKind = iota // <w:t>, which can be cut in pieces
	sign                    // a tab, a line break or a special hyphen
	trace                   // left by Word and of no meaning, such as where a page once ended
	remark                  // the mark of someone's comment, which stays when words around it go
	solid                   // a picture, a note, a field or anything we do not know
)

// run is a stretch of text with one look.
type run struct {
	span
	open  int  // where its opening tag ends
	look  span // its <w:rPr>
	fixed Reason
	atoms []atom
}

type para struct {
	Paragraph
	before      string // the text before anyone's tracked changes
	span               // from its opening tag to the end of its closing tag
	open        int    // where its opening tag ends
	props       tag    // <w:pPr>
	mark        tag    // <w:pPr><w:rPr>, the look of the paragraph's end
	section     span   // <w:sectPr>, when a section ends here
	style       string
	list, level int // -1 when the paragraph itself does not say
	outline     int // the same
	markGone    bool
	markNew     bool
	followed    bool   // the next thing beside it is a paragraph
	fixed       Reason // why nothing in it can be edited
	inList      bool
	solid       bool // it holds more than text
	runs        []*run

	now, was strings.Builder
}

// tag is an element that may have to take in something new.
type tag struct {
	span
	open, shut int // the end of its opening tag and the start of its closing tag
}

func (t tag) there() bool { return t.to > 0 }
func (t tag) empty() bool { return t.open == t.to }

type document struct {
	raw    []byte
	prefix string // what the file calls Word's own namespace, with its colon
	space  string
	lastID int // the highest number that any mark in the document has
	paras  []*para
}

// frame is one open element and what it means for everything inside it.
type frame struct {
	name   string // empty for an element that is not Word's own
	skip   bool   // nothing in here is read
	keep   bool   // spaces at the ends count
	gone   bool   // deleted by someone
	fresh  bool   // inserted by someone
	change bool
	table  bool
	fixed  Reason
	para   *para
	run    *run

	// For this element only.
	atom   bool   // it is the atom that was added last to its run
	owns   bool   // it is the run, or the paragraph
	boxed  Reason // for a form field: learned from its settings, and true of its content
	chosen bool   // one of several versions of the same thing was read
	last   *para  // the paragraph just before, with nothing but marks in between
}

type parser struct {
	*document
	want  func(int) bool // which paragraphs will be edited; their runs are kept
	stack []frame
	field int // how many fields we are in
	text  strings.Builder
}

// parse reads a document, a header, a footer or notes.
func parse(raw []byte, want func(int) bool) (*document, error) {
	p := &parser{document: &document{raw: raw}, want: want, stack: []frame{{}}}
	if err := walk(raw, p.event); err != nil {
		return nil, err
	}
	if p.space == "" {
		return nil, ErrNotWord
	}
	return p.document, nil
}

func (p *parser) event(e *event) error {
	switch e.kind {
	case opens:
		return p.opens(e)
	case shuts:
		return p.shuts(e)
	}
	if top := &p.stack[len(p.stack)-1]; top.atom && (top.name == "t" || top.name == "delText") {
		if p.text.WriteString(e.text); p.text.Len() > maxParagraph {
			return ErrTooBig
		}
	}
	return nil
}

// under is true when the open elements end with these names, the last one innermost.
func (p *parser) under(names ...string) bool {
	if len(p.stack) < len(names) {
		return false
	}
	for i, f := range p.stack[len(p.stack)-len(names):] {
		if f.name != names[i] {
			return false
		}
	}
	return true
}

// inline are the elements that runs stand in.
var inline = map[string]bool{"p": true, "smartTag": true, "customXml": true, "sdtContent": true, "hyperlink": true, "fldSimple": true, "ins": true, "del": true, "moveFrom": true, "moveTo": true, "bdo": true, "dir": true}

// boxes are settings of a form field that a program fills in, or that is locked.
var boxes = map[string]bool{"lock": true, "dataBinding": true, "text": true, "date": true, "dropDownList": true, "comboBox": true, "picture": true, "docPartObj": true, "docPartList": true, "citation": true, "bibliography": true, "equation": true, "checkbox": true}

func isChange(name string) bool {
	switch name {
	case "ins", "del", "moveFrom", "moveTo", "cellIns", "cellDel", "cellMerge":
		return true
	}
	return strings.HasSuffix(name, "Change") || strings.HasPrefix(name, "move") && strings.Contains(name, "Range") || strings.HasPrefix(name, "customXml") && strings.Contains(name, "Range")
}

// isMark is for elements that take no room between two paragraphs.
func isMark(name string) bool {
	return name == "proofErr" || strings.HasSuffix(name, "Start") || strings.HasSuffix(name, "End")
}

func (p *parser) opens(node *event) error {
	if node.depth == 1 {
		if err := p.root(node); err != nil {
			return err
		}
	} else {
		for _, a := range node.attrs {
			// One prefix with two meanings would make our own marks mean something else.
			if a.Name.Space == "xmlns" && a.Name.Local+":" == p.prefix && a.Value != p.space {
				return ErrUnsafe
			}
		}
	}
	parent := &p.stack[len(p.stack)-1]
	top := *parent
	top.name, top.atom, top.owns, top.boxed, top.chosen, top.last = "", false, false, NoReason, false, nil
	if node.main() {
		top.name = node.local
	}
	if parent.skip || parent.atom && parent.name != "" && parent.run != nil && parent.run.atoms[len(parent.run.atoms)-1].kind != solid {
		top.skip = true
		p.stack = append(p.stack, top)
		return nil
	}
	for _, a := range node.attrs {
		if a.Name.Local == "space" && strings.HasSuffix(a.Name.Space, "/XML/1998/namespace") {
			top.keep = a.Value == "preserve"
		}
	}
	if !node.main() {
		p.foreign(node, parent, &top)
		p.stack = append(p.stack, top)
		return nil
	}
	if id, err := strconv.Atoi(node.attr("id")); err == nil && id > p.lastID && id < 1<<30 {
		p.lastID = id
	}
	if isChange(node.local) {
		p.change(node, parent, &top)
	}
	if node.local != "p" && !isMark(node.local) {
		parent.last = nil
	}
	if parent.name == "r" && parent.run != nil {
		if err := p.inRun(node, &top); err != nil {
			return err
		}
		p.stack = append(p.stack, top)
		return nil
	}
	switch node.local {
	case "p":
		p.paragraph(node, parent, &top)
	case "r":
		if top.para == nil || !inline[parent.name] {
			top.skip = true
			break
		}
		top.run, top.owns = &run{span: span{node.from, 0}, open: node.to, fixed: top.fixed}, true
	case "tbl":
		top.table = true
	case "hyperlink":
		top.fixed = InLink
	case "fldSimple":
		top.fixed = InField
	case "ruby", "txbxContent":
		top.fixed = NotText
	case "sdtContent":
		if top.fixed == NoReason {
			top.fixed = parent.boxed
		}
	case "pPr":
		if parent.name == "p" {
			top.para.props = tag{span: span{node.from, 0}, open: node.to}
		}
	case "vanish":
		if p.under("r", "rPr") && node.on() {
			top.run.fixed, top.para.Hidden = InHidden, true
		}
	case "instrText", "delInstrText":
		top.skip = true
	}
	if parent.name == "sdtPr" && boxes[node.local] && !(node.local == "lock" && (node.attr("val") == "unlocked" || node.attr("val") == "sdtLocked")) {
		p.stack[len(p.stack)-2].boxed = InBox // "sdtLocked" keeps the box in place, and its text is free
	}
	if top.para != nil {
		p.setting(node, top.para)
	}
	p.stack = append(p.stack, top)
	return nil
}

// root learns which prefix stands for Word's own namespace.
func (p *parser) root(e *event) error {
	for _, a := range e.attrs {
		if a.Name.Space == "xmlns" && (a.Value == mainSpace || a.Value == strictSpace) {
			p.space = a.Value
			if p.prefix = a.Name.Local + ":"; p.prefix == prefixOf(p.raw, e.from) {
				break
			}
		}
	}
	if p.space == "" && e.main() {
		p.space = e.space // it can be read, but has no prefix to write with
	}
	if !e.main() {
		return ErrNotWord
	}
	return nil
}

// foreign handles elements that are not Word's own, such as formulas and drawings.
func (p *parser) foreign(e *event, up, f *frame) {
	up.last = nil
	if e.space == mcSpace {
		// One thing in several versions, for newer and older programs. Read the first.
		switch e.local {
		case "Choice", "Fallback":
			f.skip, up.chosen = up.chosen, true
			return
		}
	}
	if up.name == "sdtPr" && boxes[e.local] {
		p.stack[len(p.stack)-2].boxed = InBox
	}
	if f.run != nil && up.name == "r" {
		p.add(f, atom{span: span{e.from, 0}, kind: solid})
	} else if f.para != nil && inline[up.name] {
		f.run, f.owns = &run{span: span{e.from, 0}, open: e.to, fixed: NotText, atoms: []atom{{span: span{e.from, e.to}, kind: solid, fixed: NotText}}}, true
		f.para.solid = true
	}
	f.fixed = NotText
}

// change notes someone's tracked change, and what it does to the text inside.
func (p *parser) change(e *event, up, f *frame) {
	gone, fresh := e.local == "del" || e.local == "moveFrom" || e.local == "cellDel", e.local == "ins" || e.local == "moveTo" || e.local == "cellIns"
	switch {
	case up.name == "trPr" || up.name == "tcPr":
		// A whole row or cell: it counts for everything that follows inside it.
		at := &p.stack[len(p.stack)-2]
		at.change, at.gone, at.fresh = true, at.gone || gone, at.fresh || fresh
	case f.para != nil:
		f.para.Changed = true
		if p.under("p", "pPr", "rPr") {
			f.para.markGone, f.para.markNew = f.para.markGone || gone, f.para.markNew || fresh
		}
	}
	if gone || fresh {
		f.change, f.gone, f.fresh = true, f.gone || gone, f.fresh || fresh
	}
}

func (p *parser) paragraph(e *event, up, f *frame) {
	x := &para{span: span{e.from, 0}, open: e.to, list: -1, level: -1, outline: -1, fixed: f.fixed}
	x.Number, x.InTable, x.Changed = len(p.paras)+1, f.table, f.change
	if f.para != nil {
		x.Place = TextBox
	}
	p.paras = append(p.paras, x)
	if up.last != nil {
		up.last.followed = true
	}
	up.last = x
	f.para, f.run, f.owns = x, nil, true
}

// setting reads what a paragraph says about itself. Old settings inside a tracked
// change have the same names, so the place must be exact.
func (p *parser) setting(e *event, x *para) {
	number := func() int {
		n, err := strconv.Atoi(e.attr("val"))
		if err != nil || n < 0 {
			return -1
		}
		return n
	}
	switch {
	case p.under("p", "pPr"):
		switch e.local {
		case "pStyle":
			x.style = e.attr("val")
		case "outlineLvl":
			x.outline = number()
		case "rPr":
			x.mark = tag{span: span{e.from, 0}, open: e.to}
		case "sectPr":
			x.section = span{e.from, 0}
		}
	case p.under("p", "pPr", "numPr"):
		switch e.local {
		case "numId":
			x.list = number()
		case "ilvl":
			x.level = number()
		}
	}
}

// inRun handles what stands directly in a run.
func (p *parser) inRun(e *event, f *frame) error {
	a := atom{span: span{e.from, 0}, kind: sign}
	switch e.local {
	case "rPr":
		f.run.look = span{e.from, 0}
		return nil
	case "t":
		a.kind = letters
		p.text.Reset()
	case "delText":
		a.kind, f.gone = letters, true
		p.text.Reset()
	case "tab":
		a.text = "\t"
	case "br", "cr":
		a.text = "\n"
	case "noBreakHyphen":
		a.text = "\u2011"
	case "softHyphen":
		a.text = "\u00ad"
	case "lastRenderedPageBreak":
		a.kind = trace
	case "commentReference", "annotationRef":
		a.kind = remark
	case "fldChar":
		switch a.kind, a.fixed = solid, InField; e.attr("fldCharType") {
		case "begin":
			p.field++
		case "end":
			p.field = max(0, p.field-1)
		}
	default:
		a.kind = solid
		f.skip = strings.HasSuffix(e.local, "nstrText") // the code of a field
		if f.skip {
			a.fixed = InField
		}
	}
	p.add(f, a)
	return nil
}

// add puts an atom in the run. Its end is filled in when the element closes.
func (p *parser) add(f *frame, a atom) {
	if a.fixed == NoReason {
		a.fixed = f.fixed
	}
	if p.field > 0 && a.fixed == NoReason {
		a.fixed = InField
	}
	if a.kind == solid {
		if a.fixed == NoReason {
			a.fixed = NotText
		}
		f.para.solid = true
	}
	f.run.atoms = append(f.run.atoms, a)
	f.atom = true
}

func (p *parser) shuts(node *event) error {
	top := p.stack[len(p.stack)-1]
	p.stack = p.stack[:len(p.stack)-1]
	if top.skip && !top.atom {
		return nil
	}
	up := &p.stack[len(p.stack)-1]
	switch {
	case top.atom:
		a := &top.run.atoms[len(top.run.atoms)-1]
		a.to = node.to
		if top.name == "t" || top.name == "delText" {
			if a.text = p.text.String(); !top.keep {
				a.text = strings.Trim(a.text, " \t\r\n")
			}
		}
		if !top.fresh {
			top.para.was.WriteString(a.text)
		}
		if top.gone {
			a.text = ""
		}
		if top.para.now.WriteString(a.text); top.para.now.Len() > maxParagraph || top.para.was.Len() > maxParagraph {
			return ErrTooBig
		}
	case top.owns && top.run != nil:
		top.run.to = node.to
		if p.want != nil && p.want(top.para.Number) {
			top.para.runs = append(top.para.runs, top.run)
		}
	case top.owns:
		x := top.para
		x.to, x.Text = node.to, x.now.String()
		if x.before = x.Text; x.Changed {
			x.before = x.was.String()
		}
		x.now, x.was = strings.Builder{}, strings.Builder{}
	case top.name == "pPr" && up.name == "p":
		top.para.props.to, top.para.props.shut = node.to, node.from
	case top.name == "rPr" && p.under("p", "pPr"):
		top.para.mark.to, top.para.mark.shut = node.to, node.from
	case top.name == "sectPr" && p.under("p", "pPr"):
		top.para.section.to = node.to
	case top.name == "rPr" && up.name == "r" && top.run != nil:
		top.run.look.to = node.to
	}
	return nil
}
