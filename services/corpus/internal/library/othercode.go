package library

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"

	"legalai.local/legalai/libs/go/citation"
)

// counterparts are the sections in the other code for those a search names. A
// question about section 420 IPC should also find cases on section 318 BNS.
type counterparts []counterpartIn

type counterpartIn struct {
	code            string
	sections        []string // without sub-sections, as the index has them
	named, concerns []string
}

// How judgments write each code. The index holds section numbers without their
// Act, so the code's name has to be on the same passage.
var written = map[string][]string{
	"IPC": {"IPC", "I.P.C", "Penal Code"}, "CRPC": {"CrPC", "Cr.P.C", "Criminal Procedure"}, "IEA": {"Evidence Act"},
	"BNS": {"BNS", "Nyaya Sanhita"}, "BNSS": {"BNSS", "Nagarik Suraksha Sanhita"}, "BSA": {"BSA", "Sakshya Adhiniyam"},
}

var wholeSection = regexp.MustCompile(`^\d+[A-Z]*`)

func (l *Library) otherCode(ctx context.Context, query string) (counterparts, error) {
	asked, order := map[string][]string{}, []string{}
	for _, r := range citation.CodeSections(query) {
		if asked[r.Code] == nil {
			order = append(order, r.Code)
		}
		asked[r.Code] = append(asked[r.Code], r.Section)
	}
	var out counterparts
	for _, code := range order {
		change, found, err := l.Counterparts(ctx, code, strings.Join(asked[code], ", "))
		if errors.Is(err, ErrNoCode) || errors.Is(err, ErrNoSection) {
			continue // the table is not loaded; search as before
		}
		if err != nil {
			return nil, err
		}
		c := counterpartIn{code: change.New.Code}
		if code == change.New.Code {
			c.code = change.Old.Code
		}
		for _, f := range found {
			for _, p := range f.Found {
				other := p.New
				if code == change.New.Code {
					other = p.Old
				}
				if other == "" {
					continue
				}
				if s := wholeSection.FindString(other); !slices.Contains(c.sections, s) {
					c.sections = append(c.sections, s)
					c.named = append(c.named, s+" "+c.code)
				}
				if !slices.Contains(c.concerns, p.Topic) {
					c.concerns = append(c.concerns, p.Topic)
				}
			}
		}
		if len(c.sections) > 0 {
			out = append(out, c)
		}
	}
	return out, nil
}

func (all counterparts) clauses() (out []any) {
	for _, c := range all {
		out = append(out, inCode(c.code, c.sections, namedSection-3))
		// Hundreds of passages cite section 302. What it is about tells them apart.
		out = append(out, map[string]any{"match": map[string]any{"body": map[string]any{"query": strings.Join(c.concerns, " "), "boost": 0.5}}})
	}
	return out
}

// namedSection is what a section named with its code is worth. It has to outweigh
// a passage that merely repeats the number, which scores up to about 12.
const namedSection = 18

// inCode matches passages that cite one of these sections and name the code.
func inCode(code string, sections []string, boost float64) map[string]any {
	var names []any
	for _, n := range written[code] {
		names = append(names, map[string]any{"match_phrase": map[string]any{"body": n}})
	}
	return map[string]any{"constant_score": map[string]any{"boost": boost, "filter": map[string]any{"bool": map[string]any{
		"filter": []any{map[string]any{"terms": map[string]any{"sections": sections}}, map[string]any{"bool": map[string]any{"should": names, "minimum_should_match": 1}}}}}}}
}

// meaning says what the sections are about, for the search by meaning. A number
// alone means nothing to it.
func (all counterparts) meaning() string {
	var b strings.Builder
	for _, c := range all {
		b.WriteString("\nAlso section " + strings.Join(c.named[:min(len(c.named), 4)], ", ") + ". " + strings.Join(c.concerns[:min(len(c.concerns), 3)], ". "))
	}
	return b.String()
}
