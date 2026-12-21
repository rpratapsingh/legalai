package api

import (
	"context"

	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
)

func (s *server) GetContractForWord(ctx context.Context, r GetContractForWordRequestObject) (GetContractForWordResponseObject, error) {
	who := authz.From(ctx)
	out, in := ContractForWord{Edits: []EditForWord{}}, &corepb.FindChangesRequest{}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT project_id::text, document_id::text, document_name, playbook, core.can_edit(project_id) FROM agents.contract_reviews WHERE id=$1`, r.ReviewId).
			Scan(&in.ProjectId, &in.DocumentId, &out.Document, &out.Playbook, &out.CanEdit); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.id, r.topic, r.reason, e.decision, e.own_text IS NULL AND e.new_text=r.clause, e.old_text, coalesce(e.own_text, e.new_text)
			FROM agents.contract_edits e JOIN agents.contract_rules r ON r.id=e.rule_id WHERE e.review_id=$1 AND e.decision<>'rejected' ORDER BY r.position`, r.ReviewId)
		if err != nil {
			return err
		}
		out.Edits, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x EditForWord, err error) {
			return x, row.Scan(&x.RuleId, &x.Topic, &x.Reason, &x.Decision, &x.FromPlaybook, &x.Old, &x.New)
		})
		return err
	}); err != nil {
		return nil, err
	}
	for _, e := range out.Edits {
		in.Changes = append(in.Changes, &corepb.WordChange{Old: e.Old, New: e.New})
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, who), copyTime)
	defer cancel()
	got, err := s.Core.FindChanges(c, in)
	if err != nil {
		return nil, err
	}
	out.Outcome = ContractForWordOutcome(got.Outcome)
	for i := range out.Edits {
		if i >= len(got.Places) {
			break
		}
		at, e := got.Places[i], &out.Edits[i]
		if e.Paragraph = at.Paragraph; at.Reason != "" {
			why := EditForWordProblem(at.Reason)
			e.Problem = &why
		} else if e.Old != "" {
			e.Old = at.Old
		}
	}
	return GetContractForWord200JSONResponse(out), nil
}

func (s *server) TakeEditsToWord(ctx context.Context, r TakeEditsToWordRequestObject) (TakeEditsToWordResponseObject, error) {
	who, in := authz.From(ctx), &corepb.RecordExportRequest{What: "contract", ItemId: r.ReviewId.String(), Format: "addin"}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT project_id::text FROM agents.contract_reviews WHERE id=$1`, r.ReviewId).Scan(&in.ProjectId)
	}); err != nil {
		return nil, err
	}
	_, err := s.Core.RecordExport(authz.Pass(ctx, who), in)
	return TakeEditsToWord204Response{}, err
}
