package api

import (
	"context"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
)

// decided writes a lawyer's decision on the AI's work to core's activity log.
// Callers call it inside the transaction of the decision, last, so a decision is
// not kept when its entry could not be written. Only IDs and short words go
// there: what kind of thing, which one, what was decided.
func (s *server) decided(ctx context.Context, matter uuid.UUID, on string, item uuid.UUID, how string, in *uuid.UUID) error {
	r := &corepb.LogDecisionRequest{MatterId: matter.String(), On: on, ItemId: item.String(), How: how}
	if in != nil {
		r.InId = in.String()
	}
	_, err := s.Decisions.LogDecision(authz.Pass(ctx, authz.From(ctx)), r)
	return err
}

// again names taking a decision back the same way everywhere.
func again(how string) string {
	if how == "open" {
		return "reopened"
	}
	return how
}
