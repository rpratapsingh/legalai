// Package acts reads an Act with every version of its sections, and refuses a
// file that does not say where its text came from and who allowed us to use it.
package acts

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/goccy/go-yaml"
)

// Act is one file. Either Approval is filled in, or the Act is invented for
// tests and its title says so.
type Act struct {
	Key      string `yaml:"key"`
	Title    string `yaml:"title"` // with its year, as it is cited
	Number   string `yaml:"number"`
	Invented bool   `yaml:"invented"`
	Source   struct {
		Name string `yaml:"name"`
		URL  string `yaml:"url"`
		Read Day    `yaml:"read"` // when the text was copied
	} `yaml:"source"`
	Approval struct {
		By        string `yaml:"by"`
		On        Day    `yaml:"on"`
		Reference string `yaml:"reference"` // where the written answer is kept
	} `yaml:"approval"`
	Checked  Day       `yaml:"checked_until"` // amendments after this day may be missing
	Sections []Section `yaml:"sections"`
}

type Section struct {
	Number   string    `yaml:"number"`
	Heading  string    `yaml:"heading"`
	Versions []Version `yaml:"versions"`
}

// Version is how a section stood from one day until the next version began.
type Version struct {
	From Day `yaml:"from"`
	// State is in_force unless said otherwise. Unknown marks a gap in our copy.
	State   State  `yaml:"state"`
	Changed string `yaml:"changed_by"` // the amendment or judgment, in our words
	Became  string `yaml:"became"`     // the new number, when it was renumbered
	Text    string `yaml:"text"`
}

type State string

const (
	InForce    State = "in_force"
	NotYet     State = "not_yet" // passed, and not brought into force
	Struck     State = "struck_down"
	Omitted    State = "omitted"
	Renumbered State = "renumbered"
	Unknown    State = "unknown"
)

// Day is a date without a time, written 2001-04-01.
type Day struct{ time.Time }

func (d *Day) UnmarshalYAML(b []byte) (err error) {
	d.Time, err = time.Parse(time.DateOnly, strings.Trim(strings.TrimSpace(string(b)), `"'`))
	return err
}

const longest = 8000 // characters in one version; a longer one is entered by sub-section

var (
	key    = regexp.MustCompile(`^[a-z0-9-]{3,80}$`)
	number = regexp.MustCompile(`^\d{1,3}[A-Z]{0,3}(?:\(\w{1,4}\))*$`)
)

func Read(file string) (Act, error) {
	var a Act
	raw, err := os.ReadFile(file)
	if err != nil {
		return a, err
	}
	if err := yaml.UnmarshalWithOptions(raw, &a, yaml.Strict()); err != nil {
		return a, err
	}
	return a, a.Check()
}

func (a *Act) Check() error {
	var wrong []error
	refuse := func(format string, x ...any) { wrong = append(wrong, fmt.Errorf("acts: "+format, x...)) }
	if !key.MatchString(a.Key) || strings.TrimSpace(a.Title) == "" {
		refuse("an Act needs a key in small letters and a title")
	}
	if a.Source.Name == "" || a.Source.Read.IsZero() || a.Checked.IsZero() {
		refuse("say where the text came from, when it was read, and up to which day amendments were checked")
	}
	approved := a.Approval.By != "" && !a.Approval.On.IsZero() && a.Approval.Reference != ""
	switch {
	case a.Invented && !strings.HasPrefix(a.Title, "Invented "):
		refuse(`an invented Act must have a title that starts with "Invented"`)
	case a.Invented && a.Source.URL != "":
		refuse("an invented Act has no web address")
	case !a.Invented && (!approved || !strings.HasPrefix(a.Source.URL, "https://")):
		refuse("the text of a real Act needs a web address and a written approval: who, when and where it is kept")
	}
	if len(a.Sections) == 0 {
		refuse("there are no sections")
	}
	seen := map[string]bool{}
	for _, s := range a.Sections {
		if !number.MatchString(s.Number) || seen[s.Number] {
			refuse("section %q is not a number, or is there twice", s.Number)
		}
		seen[s.Number] = true
	}
	for _, s := range a.Sections {
		if s.Heading == "" || len(s.Versions) == 0 {
			refuse("section %s needs a heading and a version", s.Number)
		}
		var before time.Time
		for i := range s.Versions {
			v := &s.Versions[i]
			if v.State == "" {
				v.State = InForce
			}
			v.Text = strings.TrimSpace(v.Text)
			if v.From.IsZero() || !v.From.After(before) {
				refuse("section %s: each version must start later than the one before", s.Number)
			}
			before = v.From.Time
			switch v.State {
			case InForce, NotYet:
				if v.Text == "" {
					refuse("section %s from %s has no text", s.Number, v.From.Format(time.DateOnly))
				}
			case Struck, Omitted, Renumbered, Unknown:
				if v.Text != "" {
					refuse("section %s from %s was not in force, so it has no text of its own", s.Number, v.From.Format(time.DateOnly))
				}
			default:
				refuse("section %s: %q is not a state", s.Number, v.State)
			}
			if (v.State == Renumbered) != (v.Became != "") || v.Became != "" && !seen[v.Became] {
				refuse("section %s: a renumbered section says which section it became", s.Number)
			}
			if i > 0 && v.Changed == "" && v.State != Unknown {
				refuse("section %s from %s: say what changed it", s.Number, v.From.Format(time.DateOnly))
			}
			if utf8.RuneCountInString(v.Text) > longest {
				refuse("section %s is longer than %d characters; enter it by sub-section", s.Number, longest)
			}
		}
	}
	return errors.Join(wrong...)
}
