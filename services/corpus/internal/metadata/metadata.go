// Package metadata reads the court's own details for one judgment. It ignores
// the headnote excerpt in the same record, because that is editorial text.
package metadata

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
	"time"

	"legalai.local/legalai/libs/go/citation"
)

type Judgment struct {
	SourceID, Title, CaseNumber, Outcome string
	Citations                            []string // standard forms
	Judges                               []string
	Author                               string
	BenchSize                            int
	Decided                              time.Time
}

var (
	title   = regexp.MustCompile(`(?s)<font size='4'>\s*<strong>(.*?)</strong>`)
	report  = regexp.MustCompile(`(?s)<span class='escrText'>(.*?)</span>`)
	neutral = regexp.MustCompile(`(?s)<span class='ncDisplay'>(.*?)</span>`)
	coram   = regexp.MustCompile(`(?s)<strong>Coram :(.*?)</strong>`)
	star    = regexp.MustCompile(`(?s)<sup[^>]*Author[^>]*>.*?</sup>`)
	field   = regexp.MustCompile(`(?s)>\s*\|?\s*([A-Z][A-Za-z ]+?) :</span><font color='green'>(.*?)</font>`)
	tag     = regexp.MustCompile(`<[^>]*>`)
)

func text(s string) string {
	return strings.Join(strings.Fields(html.UnescapeString(tag.ReplaceAllString(s, " "))), " ")
}

func first(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); m != nil {
		return m[1]
	}
	return ""
}

// Parse returns what it could read. An error means the record cannot be used.
func Parse(raw []byte) (Judgment, error) {
	var in struct {
		HTML string `json:"raw_html"`
		Path string `json:"path"`
		NC   string `json:"nc_display"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return Judgment{}, fmt.Errorf("metadata: %w", err)
	}
	j := Judgment{SourceID: in.Path, Title: text(first(title, in.HTML))}
	if j.SourceID == "" || j.Title == "" {
		return j, errors.New("metadata: no identifier or title")
	}
	for _, c := range []string{text(first(neutral, in.HTML)), in.NC, text(first(report, in.HTML))} {
		if k, err := citation.Key(c); err == nil && (len(j.Citations) == 0 || j.Citations[0] != k) {
			j.Citations = append(j.Citations, k)
		}
	}
	for _, name := range strings.Split(first(coram, in.HTML), ",") {
		author := star.MatchString(name)
		if name = text(star.ReplaceAllString(name, "")); name == "" {
			continue
		}
		j.Judges = append(j.Judges, name)
		if author {
			j.Author = name
		}
	}
	for _, m := range field.FindAllStringSubmatch(in.HTML, -1) {
		switch v := text(m[2]); m[1] {
		case "Decision Date":
			j.Decided, _ = time.Parse("02-01-2006", v)
		case "Case No":
			j.CaseNumber = v
		case "Disposal Nature":
			j.Outcome = v
		case "Bench":
			j.BenchSize, _ = strconv.Atoi(strings.Fields(v + " 0")[0])
		}
	}
	if j.BenchSize == 0 {
		j.BenchSize = len(j.Judges)
	}
	if len(j.Citations) == 0 || j.Decided.IsZero() {
		return j, fmt.Errorf("metadata: %s has no citation or date", j.SourceID)
	}
	return j, nil
}
