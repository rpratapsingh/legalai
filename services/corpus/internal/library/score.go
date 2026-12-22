package library

import (
	"context"
	"fmt"
	"io"
	"slices"
	"time"

	"legalai.local/legalai/services/corpus/internal/citator"
)

// KnownTreatment is the test set in evals/treatment.yaml.
type KnownTreatment struct {
	Reviewed  bool `yaml:"reviewed"`
	Overruled []struct {
		Case   string `yaml:"case"`
		Year   int    `yaml:"year"`
		By     string `yaml:"by"`
		ByYear int    `yaml:"by_year"`
		Part   bool   `yaml:"part"`
		Date   string `yaml:"date"`
		ByDate string `yaml:"by_date"`
	} `yaml:"overruled"`
	StillReliedOn []struct {
		Case string `yaml:"case"`
		Year int    `yaml:"year"`
	} `yaml:"still_relied_on"`
}

// TreatmentScore counts known overrulings. Missing cases are not in the library,
// so they say nothing about the rules.
type TreatmentScore struct{ Known, Missing, Marked, RightCourt, FalseAlarms int }

// ScoreTreatment compares what was found with what is known.
func (l *Library) ScoreTreatment(ctx context.Context, known KnownTreatment, out io.Writer) (s TreatmentScore, err error) {
	cases, err := l.cases(ctx)
	if err != nil {
		return s, err
	}
	reg := citator.NewRegister(cases)
	find := func(name string, year int, date string) *citator.Case {
		left, right := citator.Parties(name)
		if day, err := time.Parse(time.DateOnly, date); err == nil {
			return reg.ByName(left, right, day, day)
		}
		return reg.ByName(left, right, time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(year, 12, 31, 0, 0, 0, 0, time.UTC))
	}
	later := func(c *citator.Case) ([]Later, error) {
		found, err := l.later(ctx, `t.cited_id=$1 AND t.kind = ANY($2) AND t.review<>'rejected'`, 2000, c.ID, negative)
		return oneOfEach(found), err
	}
	bad := []string{"overruled", "partly_overruled", "disapproved", "per_incuriam"}
	for _, x := range known.Overruled {
		s.Known++
		c, by := find(x.Case, x.Year, x.Date), find(x.By, x.ByYear, x.ByDate)
		if c == nil || by == nil {
			s.Missing++
			fmt.Fprintf(out, "not in the library  %s (%d: %v, %d: %v)\n", x.Case, x.Year, c != nil, x.ByYear, by != nil)
			continue
		}
		found, err := later(c)
		if err != nil {
			return s, err
		}
		marked, right := false, false
		for _, f := range found {
			if slices.Contains(bad, f.Kind) {
				marked = true
				right = right || f.By != nil && f.By.ID == by.ID
			}
		}
		state := "MISSED             "
		if marked {
			s.Marked++
			state = "marked, by another "
		}
		if right {
			s.RightCourt++
			state = "found              "
		}
		fmt.Fprintf(out, "%s %s\n", state, x.Case)
	}
	for _, x := range known.StillReliedOn {
		c := find(x.Case, x.Year, "")
		if c == nil {
			fmt.Fprintf(out, "not in the library  %s\n", x.Case)
			continue
		}
		found, err := later(c)
		if err != nil {
			return s, err
		}
		for _, f := range found {
			if f.Kind == "overruled" {
				s.FalseAlarms++
				fmt.Fprintf(out, "FALSE ALARM         %s: %s\n", x.Case, f.Sentence)
			}
		}
	}
	return s, nil
}
