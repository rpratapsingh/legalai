package api

import (
	"context"
	"slices"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	"legalai.local/legalai/libs/go/later"
)

// addLater marks every judgment among the sources.
func (s *server) addLater(ctx context.Context, paragraphs []Paragraph) {
	var ids []string
	for _, p := range paragraphs {
		for _, x := range p.Sources {
			if x.Kind == "law" && !slices.Contains(ids, x.PassageId) {
				ids = append(ids, x.PassageId)
			}
		}
	}
	marks := later.Marks(ctx, s.law, ids)
	for i := range paragraphs {
		for j := range paragraphs[i].Sources {
			x := &paragraphs[i].Sources[j]
			if x.Kind != "law" {
				continue
			}
			m := marks[x.PassageId]
			x.Later = &LaterSummary{Checked: m.Checked}
			if m.Kind != "" {
				kind := LaterKind(m.Kind)
				x.Later.Kind, x.Later.Confirmed = &kind, &m.Confirmed
			}
		}
	}
}

func judgment(j *cpb.Judgment) *Judgment {
	if j == nil {
		return nil
	}
	return &Judgment{Title: j.Title, Citations: append([]string{}, j.Citations...), Decided: j.Decided, BenchSize: int(j.BenchSize)}
}

func laterTreatment(r *cpb.GetTreatmentResponse, passage string) *LaterTreatment {
	out := &LaterTreatment{Events: []LaterEvent{}}
	t, ok := r.GetByPassage()[passage]
	if !ok {
		return out
	}
	out.JudgmentsChecked, out.CheckedUntil = int(r.JudgmentsChecked), r.CheckedUntil
	out.FollowedBy, out.DistinguishedBy = int(t.FollowedBy), int(t.DistinguishedBy)
	for _, e := range t.Negative {
		if e.FoundIn == nil {
			continue
		}
		out.Events = append(out.Events, LaterEvent{Kind: LaterKind(e.Kind), Confirmed: e.Confirmed, SmallerBench: e.SmallerBench, By: judgment(e.By), FoundIn: *judgment(e.FoundIn),
			PassageId: e.PassageId, Paragraph: int(e.Paragraph), Page: int(e.Page), Sentence: e.Sentence})
	}
	return out
}
