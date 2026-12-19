package main

import (
	"testing"

	"github.com/goccy/go-yaml"
)

func scores(top10, right, refused float64, fake int) Scores {
	return Scores{Profile: "x", Search: map[string]map[string]float64{"both": {"top10": top10}}, CitesRightCase: right, WronglyRefused: refused, FabricatedSources: fake}
}

func TestWhatBlocksAMerge(t *testing.T) {
	old := scores(0.8, 0.5, 0, 0)
	for name, c := range map[string]struct {
		old, now Scores
		want     int
	}{
		"same":                        {old, old, 0},
		"better":                      {old, scores(0.9, 0.6, 0, 0), 0},
		"within chance":               {old, scores(0.75, 0.45, 0.05, 0), 0},
		"search fell":                 {old, scores(0.7, 0.5, 0, 0), 1},
		"everything fell":             {old, scores(0.5, 0.2, 0.3, 0), 3},
		"one made-up source":          {old, scores(0.9, 0.9, 0, 1), 1},
		"made-up source, no baseline": {Scores{}, scores(0.9, 0.9, 0, 1), 1},
		"first run":                   {Scores{}, old, 0},
	} {
		if got := compare(c.old, c.now); len(got) != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

func TestTheSetsThemselvesAreChecked(t *testing.T) {
	parse := func(y string) error {
		var r researchSet
		if err := yaml.Unmarshal([]byte(y), &r); err != nil {
			return err
		}
		return r.valid()
	}
	if err := parse(`questions: [{ask: x, find: ["1999_2_989_997", "S_1994_4_617_627"]}]`); err != nil {
		t.Error(err)
	}
	for _, y := range []string{`questions: [{ask: x, find: [1999_2_989_997]}]`, `questions: [{ask: x, find: []}]`, `questions: [{find: ["1999_2_989_997"]}]`} {
		if parse(y) == nil {
			t.Errorf("accepted %s", y)
		}
	}
}
