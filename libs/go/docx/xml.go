package docx

import (
	"bytes"
	"encoding/xml"
	"io"
	"strings"
	"unicode/utf8"
)

const (
	mainSpace   = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	strictSpace = "http://purl.oclc.org/ooxml/wordprocessingml/main" // the same words in "Strict" files
	mcSpace     = "http://schemas.openxmlformats.org/markup-compatibility/2006"
)

type kind int

const (
	opens kind = iota
	shuts
	words
)

// event is one piece of XML with its place in the bytes. An element such as <a/>
// opens and then shuts, and the second event is empty.
type event struct {
	kind         kind
	space, local string
	attrs        []xml.Attr
	from, to     int
	empty        bool
	text         string
	depth        int // of an element; the root has 1
}

func (e *event) main() bool { return e.space == mainSpace || e.space == strictSpace }

// attr finds an attribute by name, whatever its prefix. Word never uses one name
// twice in one element.
func (e *event) attr(local string) string {
	for _, a := range e.attrs {
		if a.Name.Local == local && a.Name.Space != "xmlns" {
			return a.Value
		}
	}
	return ""
}

// on reads a switch such as <w:vanish/>, which may also say that it is off.
func (e *event) on() bool {
	switch e.attr("val") {
	case "0", "false", "off":
		return false
	}
	return true
}

// walk reads one part. The decoder knows no entities but XML's own five, and a
// DOCTYPE is refused, so nothing can be fetched or blown up.
func walk(raw []byte, each func(*event) error) error {
	d := xml.NewDecoder(bytes.NewReader(raw))
	depth, roots := 0, 0
	for {
		from := int(d.InputOffset())
		tok, err := d.Token()
		if err == io.EOF {
			if roots != 1 {
				return ErrDamaged
			}
			return nil
		}
		if err != nil {
			return ErrDamaged
		}
		e := event{from: from, to: int(d.InputOffset())}
		switch t := tok.(type) {
		case xml.Directive:
			return ErrUnsafe
		case xml.StartElement:
			if depth == 0 {
				if roots++; roots > 1 {
					return ErrDamaged
				}
			}
			if depth++; depth > maxDepth {
				return ErrTooBig
			}
			if loose(t.Name.Space) {
				return ErrDamaged
			}
			for _, a := range t.Attr {
				if a.Name.Space != "xmlns" && loose(a.Name.Space) {
					return ErrDamaged
				}
			}
			e.kind, e.space, e.local, e.attrs, e.depth = opens, t.Name.Space, t.Name.Local, t.Attr, depth
			e.empty = raw[e.to-2] == '/'
		case xml.EndElement:
			e.kind, e.space, e.local, e.depth = shuts, t.Name.Space, t.Name.Local, depth
			e.empty = e.from == e.to
			depth--
		case xml.CharData:
			e.kind, e.text = words, string(t)
		default:
			continue
		}
		if err := each(&e); err != nil {
			return err
		}
	}
}

// loose is true for a prefix that was never declared: the decoder then leaves it
// as it is, and Word refuses the file.
func loose(space string) bool { return space != "" && space != "xml" && !strings.Contains(space, ":") }

// prefixOf reads the prefix of the tag at this place, with its colon.
func prefixOf(raw []byte, from int) string {
	tag := raw[from+1:]
	if i := bytes.IndexAny(tag, ": \t\r\n/>"); i >= 0 && tag[i] == ':' {
		return string(tag[:i+1])
	}
	return ""
}

// escape makes words safe inside an element and inside an attribute.
func escape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s)) // a strings.Builder does not fail
	return b.String()
}

// Clean drops what a file cannot hold, such as control characters that a scan may
// leave in a text.
func Clean(s string) string {
	if !utf8.ValidString(s) {
		s = strings.ToValidUTF8(s, "\uFFFD")
	}
	return strings.Map(func(r rune) rune {
		if storable(r) {
			return r
		}
		return -1
	}, strings.ReplaceAll(s, "\r\n", "\n"))
}

func storable(r rune) bool {
	return r == '\n' || r == '\t' || r >= 0x20 && r != 0x7f && r != 0xFFFE && r != 0xFFFF
}

// splice puts text in the place of raw[from:to].
type splice struct {
	from, to int
	text     string
}

// apply makes all splices, which must be in order and apart from each other.
func apply(raw []byte, all []splice) ([]byte, error) {
	size, at := len(raw), 0
	for _, s := range all {
		if s.from < at || s.to < s.from || s.to > len(raw) {
			return nil, errCheck
		}
		size, at = size+len(s.text), s.to
	}
	out := make([]byte, 0, size)
	at = 0
	for _, s := range all {
		out = append(append(out, raw[at:s.from]...), s.text...)
		at = s.to
	}
	return append(out, raw[at:]...), nil
}

// addToRoot puts text at the end of the root element. The text is made with the
// prefix that the root itself uses.
func addToRoot(raw []byte, root string, text func(prefix string) string) ([]byte, error) {
	var put splice
	var open event
	err := walk(raw, func(e *event) error {
		switch {
		case e.kind == opens && e.depth == 1:
			if e.local != root {
				return ErrDamaged
			}
			open = *e
		case e.kind == shuts && e.depth == 1:
			prefix := prefixOf(raw, open.from)
			put = splice{e.from, e.from, text(prefix)}
			if open.empty {
				tag := bytes.TrimRight(raw[open.from:open.to], "/> \t\r\n")
				put = splice{open.from, open.to, string(tag) + ">" + text(prefix) + "</" + prefix + root + ">"}
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return apply(raw, []splice{put})
}
