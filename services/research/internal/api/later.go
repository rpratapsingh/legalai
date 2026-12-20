package api

import (
	"context"
	"log/slog"
	"time"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
)

// treatment asks the law library what happened later to these passages'
// judgments. It is never stored with an answer: what is known changes, and an
// old thread must show today's answer. Nil means the check could not be made.
func (s *server) treatment(ctx context.Context, passages []string) *cpb.GetTreatmentResponse {
	if len(passages) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, err := s.law.GetTreatment(ctx, &cpb.GetTreatmentRequest{PassageIds: passages})
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "later treatment could not be read")
		}
		return nil
	}
	if r.JudgmentsChecked == 0 {
		return nil
	}
	return r
}

// addLater marks every judgment among the sources, in batches the library takes.
func (s *server) addLater(ctx context.Context, paragraphs []Paragraph) {
	var ids []string
	seen := map[string]bool{}
	for _, p := range paragraphs {
		for _, x := range p.Sources {
			if x.Kind == "law" && !seen[x.PassageId] {
				seen[x.PassageId] = true
				ids = append(ids, x.PassageId)
			}
		}
	}
	known := map[string]*cpb.Treatment{}
	for from := 0; from < len(ids); from += 200 {
		if r := s.treatment(ctx, ids[from:min(from+200, len(ids))]); r != nil {
			for id, t := range r.ByPassage {
				known[id] = t
			}
		}
	}
	for i := range paragraphs {
		for j := range paragraphs[i].Sources {
			x := &paragraphs[i].Sources[j]
			if x.Kind != "law" {
				continue
			}
			t, ok := known[x.PassageId]
			x.Later = &LaterSummary{Checked: ok}
			if ok && len(t.Negative) > 0 {
				kind, confirmed := LaterKind(t.Negative[0].Kind), t.Negative[0].Confirmed
				x.Later.Kind, x.Later.Confirmed = &kind, &confirmed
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
