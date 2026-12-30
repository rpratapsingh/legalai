package api

import (
	"maps"
	"slices"
)

// confidence says how well an answer is backed, from the checks its paragraphs
// passed. The model has no say in it. It is worked out each time the answer is
// read, because a later judgment may have changed what a source is worth.
func confidence(q Question) *Confidence {
	if len(q.Paragraphs) == 0 {
		return nil
	}
	doubtful, why := 0, []ConfidenceReasons{}
	add := func(r ConfidenceReasons) {
		if !slices.Contains(why, r) {
			why = append(why, r)
		}
	}
	for _, p := range q.Paragraphs {
		if p.Quoted == nil { // saved before this was noted
			return nil
		}
		if !*p.Quoted {
			add(ConfidenceReasonsNoQuote)
		}
		if p.Warning != nil {
			doubtful++
			add(ConfidenceReasonsLookFirst)
		}
		if slices.ContainsFunc(p.Sources, func(s Source) bool { return s.Later != nil && (s.Later.Kind != nil || !s.Later.Checked) }) {
			add(ConfidenceReasonsLaterTreatment)
		}
	}
	if q.Removed > 0 {
		add(ConfidenceReasonsRemoved)
	}
	if q.KeywordOnly {
		add(ConfidenceReasonsExactWordsOnly)
	}
	level := ConfidenceLevelMedium
	switch {
	case len(why) == 0:
		level = ConfidenceLevelHigh
	case doubtful*2 >= len(q.Paragraphs), q.Removed > len(q.Paragraphs):
		level = ConfidenceLevelLow
	}
	return &Confidence{Level: level, Reasons: why}
}

func removedWhy(points map[string]int) []RemovedWhy {
	out := []RemovedWhy{}
	for _, why := range slices.Sorted(maps.Keys(points)) {
		out = append(out, RemovedWhy{Why: why, Points: points[why]})
	}
	return out
}
