// Package codes reads the mapping between the old and new criminal codes and
// refuses it when a section is missing, unknown or described in two ways.
package codes

import (
	"encoding/csv"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
)

// Kind says what happened to a section.
type Kind string

const (
	Same    Kind = "same"    // one section became one section, and no change of substance was noticed
	Changed Kind = "changed" // one section became one section, and the note says what changed
	Split   Kind = "split"   // an old section went to more than one place
	Merged  Kind = "merged"  // several old sections are now in one section
	Dropped Kind = "dropped" // nothing replaces it
	New     Kind = "new"     // it replaces nothing
)

// Place is a section, or a part of one.
type Place struct{ Number, Sub string }

func (p Place) String() string { return p.Number + p.Sub }

type Row struct {
	Old, New    *Place
	Kind        Kind
	Topic, Note string
}

type Section struct {
	Number string
	Page   int
}

type Code struct {
	Code     string    `yaml:"code"`
	Title    string    `yaml:"title"`
	Act      string    `yaml:"act"`
	URL      string    `yaml:"url"`
	SHA256   string    `yaml:"sha256"`
	Edition  string    `yaml:"edition"`
	Listed   string    `yaml:"sections"`
	Sections []Section `yaml:"-"`
}

// Pair is an old code, the new one that replaced it, and how they match.
type Pair struct {
	Old        Code      `yaml:"old"`
	New        Code      `yaml:"new"`
	File       string    `yaml:"rows"`
	Rule       string    `yaml:"rule"` // which cases stay under the old code
	RuleSource string    `yaml:"rule_source"`
	Changeover time.Time `yaml:"-"`
	Rows       []Row     `yaml:"-"`
}

var place = regexp.MustCompile(`^(\d{1,3}[A-Z]{0,2})((?:\([0-9a-z]{1,3}\))*)$`)

// ParsePlace reads "376", "376DA" or "137(1)(b)".
func ParsePlace(s string) (Place, error) {
	m := place.FindStringSubmatch(s)
	if m == nil {
		return Place{}, fmt.Errorf("codes: %q is not a section", s)
	}
	return Place{m[1], m[2]}, nil
}

// Read loads codes.yaml and the rows beside it, and checks them.
func Read(folder string) ([]Pair, error) {
	raw, err := os.ReadFile(filepath.Join(folder, "codes.yaml"))
	if err != nil {
		return nil, err
	}
	var file struct {
		Changeover string `yaml:"changeover"`
		Pairs      []Pair `yaml:"pairs"`
	}
	if err := yaml.UnmarshalWithOptions(raw, &file, yaml.Strict()); err != nil {
		return nil, err
	}
	day, err := time.Parse(time.DateOnly, file.Changeover)
	if err != nil {
		return nil, fmt.Errorf("codes: changeover: %w", err)
	}
	if len(file.Pairs) == 0 {
		return nil, errors.New("codes: no pairs")
	}
	for i := range file.Pairs {
		p := &file.Pairs[i]
		p.Changeover = day
		for _, c := range []*Code{&p.Old, &p.New} {
			if err := c.list(); err != nil {
				return nil, err
			}
		}
		if p.Rows, err = readRows(filepath.Join(folder, filepath.Base(p.File))); err != nil {
			return nil, fmt.Errorf("%s: %w", p.File, err)
		}
		if err := p.Check(); err != nil {
			return nil, fmt.Errorf("%s:\n%w", p.File, err)
		}
	}
	return file.Pairs, nil
}

func (c *Code) list() error {
	for _, f := range strings.Fields(c.Listed) {
		number, page, _ := strings.Cut(f, "@")
		at, err := ParsePlace(number)
		n, perr := strconv.Atoi(page)
		if err != nil || perr != nil || at.Sub != "" || n < 1 {
			return fmt.Errorf("codes: %s: cannot read the section %q", c.Code, f)
		}
		c.Sections = append(c.Sections, Section{number, n})
	}
	if c.Code == "" || c.URL == "" || c.SHA256 == "" || len(c.Sections) == 0 {
		return fmt.Errorf("codes: %q needs a code, a source and its sections", c.Title)
	}
	return nil
}

func readRows(path string) ([]Row, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }() // only read
	r := csv.NewReader(f)
	r.FieldsPerRecord = 5
	lines, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	if len(lines) == 0 || strings.Join(lines[0], ",") != "old,new,kind,topic,note" {
		return nil, errors.New("codes: the first line must be old,new,kind,topic,note")
	}
	var out []Row
	for _, l := range lines[1:] {
		row := Row{Kind: Kind(l[2]), Topic: l[3], Note: l[4]}
		for i, side := range []**Place{&row.Old, &row.New} {
			if l[i] == "" {
				continue
			}
			p, err := ParsePlace(l[i])
			if err != nil {
				return nil, err
			}
			*side = &p
		}
		out = append(out, row)
	}
	return out, nil
}

// Check reports everything wrong with the rows at once. Every section of both
// codes must be there, and each row's kind must fit the other rows: a lawyer
// confirms what a row says, so it must not say "same" about half of a split.
func (p *Pair) Check() error {
	var wrong []error
	say := func(format string, a ...any) { wrong = append(wrong, fmt.Errorf(format, a...)) }
	known := func(c *Code) map[string]bool {
		m := map[string]bool{}
		for _, s := range c.Sections {
			if m[s.Number] {
				say("%s section %s is listed twice", c.Code, s.Number)
			}
			m[s.Number] = true
		}
		return m
	}
	oldKnown, newKnown := known(&p.Old), known(&p.New)
	places, intoSection := map[string]map[string]bool{}, map[string]map[string]bool{}
	add := func(m map[string]map[string]bool, k, v string) {
		if m[k] == nil {
			m[k] = map[string]bool{}
		}
		m[k][v] = true
	}
	seen, oldSeen, newSeen := map[string]bool{}, map[string]bool{}, map[string]bool{}
	alone := map[string]int{} // rows for an old section that go nowhere
	for _, r := range p.Rows {
		if r.Old != nil {
			oldSeen[r.Old.Number] = true
			if !oldKnown[r.Old.Number] {
				say("%s has no section %s", p.Old.Code, r.Old)
			}
			if r.New == nil {
				alone[r.Old.Number]++
			}
		}
		if r.New != nil {
			newSeen[r.New.Number] = true
			if !newKnown[r.New.Number] {
				say("%s has no section %s", p.New.Code, r.New)
			}
		}
		if r.Old != nil && r.New != nil {
			add(places, r.Old.Number, r.New.String())
			add(intoSection, r.New.Number, r.Old.Number)
		}
		if key := r.name(); seen[key] {
			say("%s is there twice", key)
		} else {
			seen[key] = true
		}
		if strings.TrimSpace(r.Topic) == "" {
			say("%s needs a topic", r.name())
		}
	}
	for _, r := range p.Rows {
		want := r.Kind
		switch {
		case r.Old == nil && r.New == nil:
			say("a row has no section on either side")
		case r.Old == nil:
			want = New
		case r.New == nil:
			want = Dropped
		case len(places[r.Old.Number]) > 1:
			want = Split
		case len(intoSection[r.New.Number]) > 1:
			want = Merged
		case r.Note != "":
			want = Changed
		default:
			want = Same
		}
		if r.Kind != want {
			say("%s says %q, but the rows make it %q", r.name(), r.Kind, want)
		}
		if r.Old != nil && alone[r.Old.Number] > 0 && len(places[r.Old.Number]) > 0 {
			say("%s section %s is both dropped and mapped", p.Old.Code, r.Old.Number)
		}
	}
	for _, s := range p.Old.Sections {
		if !oldSeen[s.Number] {
			say("%s section %s has no row", p.Old.Code, s.Number)
		}
	}
	for _, s := range p.New.Sections {
		if !newSeen[s.Number] {
			say("%s section %s has no row", p.New.Code, s.Number)
		}
	}
	if p.Rule == "" || p.RuleSource == "" {
		say("%s to %s needs the rule on older cases and its source", p.Old.Code, p.New.Code)
	}
	return errors.Join(wrong...)
}

func (r Row) name() string {
	side := func(p *Place) string {
		if p == nil {
			return "nothing"
		}
		return p.String()
	}
	return side(r.Old) + " to " + side(r.New)
}
