package api

import (
	"context"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
)

// CopyContract sends only what the database says a lawyer accepted. The browser
// chooses nothing but whether the reasons go along.
func (s *server) CopyContract(ctx context.Context, r CopyContractRequestObject) (CopyContractResponseObject, error) {
	who := authz.From(ctx)
	if r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	request := &corepb.CopyWithChangesRequest{NewFileId: r.Body.Id.String()}
	var topics []string
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT matter_id::text, file_id::text FROM agents.contract_reviews WHERE id=$1 AND core.can_edit(matter_id)`, r.ReviewId).Scan(&request.MatterId, &request.FileId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT r.topic, r.reason, e.old_text, coalesce(e.own_text, e.new_text) FROM agents.contract_edits e JOIN agents.contract_rules r ON r.id=e.rule_id
			WHERE e.review_id=$1 AND e.decision='accepted' ORDER BY r.position, r.id`, r.ReviewId)
		if err != nil {
			return err
		}
		request.Changes, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*corepb.WordChange, error) {
			var topic, why string
			c := &corepb.WordChange{}
			err := row.Scan(&topic, &why, &c.Old, &c.New)
			topics = append(topics, topic)
			if r.Body.Comments != nil && *r.Body.Comments {
				c.Comment = strings.TrimSuffix(topic+": "+why, ": ")
			}
			return c, err
		})
		return err
	}); err != nil {
		return nil, err
	}
	out := ContractCopy{Outcome: "nothing", NotMade: []EditNotMade{}}
	if len(request.Changes) == 0 {
		return CopyContract200JSONResponse(out), nil
	}
	c, cancel := context.WithTimeout(authz.Pass(ctx, who), copyTime)
	defer cancel()
	got, err := s.Core.CopyWithChanges(c, request)
	if err != nil {
		return nil, err
	}
	out.Outcome, out.Name, out.AddedAfter = ContractCopyOutcome(got.Outcome), got.Name, got.AddedAfter
	for _, x := range got.Refused {
		if x.Change >= 0 && int(x.Change) < len(topics) {
			out.NotMade = append(out.NotMade, EditNotMade{Topic: topics[x.Change], Reason: EditNotMadeReason(x.Reason)})
		}
	}
	if out.Outcome == "made" {
		out.Made = len(request.Changes) - len(out.NotMade)
	}
	return CopyContract200JSONResponse(out), nil
}
