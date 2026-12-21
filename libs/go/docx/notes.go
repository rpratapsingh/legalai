package docx

import (
	"fmt"
	"path"
	"strconv"
	"strings"
)

// notes is the file's list of comments. It is made when there is none yet.
type notes struct {
	pack    *pack
	name    string // its part
	raw     []byte // nil when the part is new
	space   string
	prefix  string
	used    map[int]bool
	next    int
	head    string // the author and the time
	all     strings.Builder
	waiting map[*op]string // the closing marks of comments whose words go on
}

const (
	relSpace       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	strictRelSpace = "http://purl.oclc.org/ooxml/officeDocument/relationships/"
	commentsType   = "application/vnd.openxmlformats-officedocument.wordprocessingml.comments+xml"
)

func (p *pack) openNotes(d *document, by Author) (*notes, error) {
	n := &notes{pack: p, space: d.space, prefix: "w:", used: map[int]bool{}, waiting: map[*op]string{}}
	for _, r := range p.rels {
		if r.kind != "comments" {
			continue
		}
		raw, err := p.relPart(r)
		if err != nil {
			return nil, err
		}
		n.raw, n.name, n.prefix = raw, p.parts[strings.ToLower(r.target)].Name, ""
		err = walk(raw, func(e *event) error {
			if e.kind != opens {
				return nil
			}
			if e.depth == 1 {
				for _, a := range e.attrs {
					if a.Name.Space == "xmlns" && a.Value == e.space && e.main() {
						n.prefix = a.Name.Local + ":"
					}
				}
				if e.local != "comments" || n.prefix == "" {
					return ErrUnsafe
				}
			}
			if id, err := strconv.Atoi(e.attr("id")); err == nil && e.local == "comment" {
				n.used[id] = true
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		break
	}
	q := n.prefix
	n.head = fmt.Sprintf(` %sauthor="%s" %sdate="%s" %sinitials="%s">`, q, escape(by.Name), q, by.Time.UTC().Format("2006-01-02T15:04:05Z"), q, escape(initials(by.Name)))
	return n, nil
}

func initials(name string) string {
	out := ""
	for _, w := range strings.Fields(name) {
		for _, r := range w {
			out += string(r)
			break
		}
		if len([]rune(out)) == 4 {
			break
		}
	}
	return out
}

// add takes in one comment and gives it a number that none has.
func (n *notes) add(text string) int {
	for n.used[n.next] {
		n.next++
	}
	id, q := n.next, n.prefix
	n.next++
	fmt.Fprintf(&n.all, `<%scomment %sid="%d"%s`, q, q, id, n.head)
	for i, line := range strings.Split(text, "\n") {
		n.all.WriteString("<" + q + "p>")
		if i == 0 {
			n.all.WriteString("<" + q + "r><" + q + "annotationRef/></" + q + "r>")
		}
		for j, part := range strings.Split(line, "\t") {
			n.all.WriteString("<" + q + "r>")
			if j > 0 {
				n.all.WriteString("<" + q + "tab/>")
			}
			n.all.WriteString("<" + q + `t xml:space="preserve">` + escape(part) + "</" + q + "t></" + q + "r>")
		}
		n.all.WriteString("</" + q + "p>")
	}
	n.all.WriteString("</" + q + "comment>")
	return id
}

// save adds the comments to the file. A new list also needs its type and a pointer
// from the document.
func (n *notes) save(changed map[string][]byte) (err error) {
	if n.all.Len() == 0 {
		return nil
	}
	if n.raw != nil {
		changed[n.name], err = addToRoot(n.raw, "comments", func(string) string { return n.all.String() })
		return err
	}
	p := n.pack
	taken := func(name string) bool { return p.parts[strings.ToLower(name)] != nil }
	dir := path.Dir(p.main)
	if n.name = path.Join(dir, "comments.xml"); taken(n.name) {
		n.name = unused(path.Join(strings.ReplaceAll(dir, "%", "%%"), "comments%d.xml"), taken)
	}
	changed[n.name] = []byte(xmlHead + `<w:comments xmlns:w="` + n.space + `">` + n.all.String() + `</w:comments>`)

	types := p.parts["[content_types].xml"]
	if types == nil {
		return ErrDamaged
	}
	raw, err := p.get(types.Name)
	if err != nil {
		return err
	}
	changed[types.Name], err = addToRoot(raw, "Types", func(q string) string {
		return fmt.Sprintf(`<%sOverride PartName="/%s" ContentType="%s"/>`, q, escape(n.name), commentsType)
	})
	if err != nil {
		return err
	}
	id := unused("rId%d", func(s string) bool {
		for _, r := range p.rels {
			if strings.EqualFold(r.id, s) {
				return true
			}
		}
		return false
	})
	kind := relSpace
	if n.space == strictSpace {
		kind = strictRelSpace
	}
	pointer := func(q string) string {
		return fmt.Sprintf(`<%sRelationship Id="%s" Type="%scomments" Target="%s"/>`, q, id, kind, escape(path.Base(n.name)))
	}
	name := relsName(p.main)
	if f := p.parts[strings.ToLower(name)]; f != nil {
		if raw, err = p.get(f.Name); err != nil {
			return err
		}
		changed[f.Name], err = addToRoot(raw, "Relationships", pointer)
		return err
	}
	changed[name] = []byte(xmlHead + `<Relationships xmlns="` + relsSpace + `">` + pointer("") + `</Relationships>`)
	return nil
}
