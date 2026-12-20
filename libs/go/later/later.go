// Package later asks the law library what later judgments did to cited ones. The
// answer is never stored: what is known changes, and an old thread must show
// today's view.
package later

import (
	"context"
	"log/slog"
	"time"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
)

// Mark is what is shown beside a citation. Checked is false when the check could
// not be made, which must never look like a clean result.
type Mark struct {
	Checked   bool
	Kind      string // empty when nothing negative was found
	Confirmed bool
}

// Read returns nil when the check could not be made or has never run.
func Read(ctx context.Context, law cpb.CorpusServiceClient, passages []string) *cpb.GetTreatmentResponse {
	if len(passages) == 0 {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, err := law.GetTreatment(ctx, &cpb.GetTreatmentRequest{PassageIds: passages})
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

// Marks gives a mark for every passage, in batches the library takes.
func Marks(ctx context.Context, law cpb.CorpusServiceClient, passages []string) map[string]Mark {
	out := map[string]Mark{}
	for from := 0; from < len(passages); from += 200 {
		batch := passages[from:min(from+200, len(passages))]
		r := Read(ctx, law, batch)
		for _, id := range batch {
			m := Mark{}
			if t, ok := r.GetByPassage()[id]; ok {
				m.Checked = true
				if len(t.Negative) > 0 {
					m.Kind, m.Confirmed = t.Negative[0].Kind, t.Negative[0].Confirmed
				}
			}
			out[id] = m
		}
	}
	return out
}
