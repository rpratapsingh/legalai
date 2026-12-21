// Package docx reads Word files and writes edits into a copy as Word's own
// tracked changes. It also makes portrait drafts.
//
// Every file is treated as hostile. Nothing in it is followed: no link, template,
// macro, embedded object or entity. Sizes and depth are limited. Still, open a
// stranger's file only in a process of its own, as services/ingest does.
//
// An edit is spliced into the bytes of the part it belongs to, so whatever it does
// not touch stays byte for byte as it was. Before a file is returned it is read
// again: refusing every change must give the old text, and accepting every change
// must give the new one.
package docx

import "errors"

// Errors say what is wrong with a file and never quote it.
var (
	ErrNotWord = errors.New("docx: this is not a Word file")
	ErrDamaged = errors.New("docx: the file is damaged")
	ErrTooBig  = errors.New("docx: the file is larger or more complex than we open")
	ErrUnsafe  = errors.New("docx: the file is built in a way that no real Word file is")
	errCheck   = errors.New("docx: the edited copy did not pass its own check")
)

const (
	MaxFile      = 100 << 20 // the file as it is stored
	maxParts     = 10_000
	maxUnpacked  = 1 << 30   // all parts, as the file itself declares them
	maxPart      = 64 << 20  // one part that we read
	maxRead      = 128 << 20 // all parts that we read
	maxDepth     = 256       // of elements inside each other
	maxParagraph = 1 << 20   // text in one paragraph
	maxNew       = 100_000   // characters in new words or a comment
	maxName      = 255       // characters in an author's name
	MaxEdits     = 5_000
)

// Place is where a paragraph stands. Only those in the body can be edited.
type Place int

const (
	Body Place = iota
	TextBox
	Header
	Footer
	Note // a footnote or an endnote
)

// Paragraph is one paragraph as a reader of the final version sees it: with what
// others inserted, and without what they deleted. Pictures, formulas and symbols
// leave nothing in the text.
type Paragraph struct {
	Number    int // from 1, in reading order; an edit names this
	Text      string
	Heading   int    // 1 to 9, or 0
	ListLevel int    // 1 to 9, or 0 when it is in no list
	Label     string // the number Word shows, such as "2.1" or "(a)"; empty when not known
	InTable   bool
	Changed   bool // it already holds someone's tracked changes
	Hidden    bool // some of its text is hidden, so a person may not see it in Word
	Place     Place
}

// Read returns every paragraph. Headers, footers and notes come last.
func Read(file []byte) ([]Paragraph, error) {
	p, err := openPackage(file)
	if err != nil {
		return nil, err
	}
	main, err := p.document(nil)
	if err != nil {
		return nil, err
	}
	out := make([]Paragraph, 0, len(main.paras))
	for _, x := range main.paras {
		out = append(out, x.Paragraph)
	}
	for _, r := range p.rels {
		place, ok := map[string]Place{"header": Header, "footer": Footer, "footnotes": Note, "endnotes": Note}[r.kind]
		if !ok {
			continue
		}
		raw, err := p.relPart(r)
		if err != nil {
			return nil, err
		}
		d, err := parse(raw, nil)
		if err != nil {
			return nil, err
		}
		for _, x := range d.paras {
			if x.Text == "" {
				continue
			}
			x.Number, x.Place = len(out)+1, place
			out = append(out, x.Paragraph)
		}
	}
	return out, nil
}
