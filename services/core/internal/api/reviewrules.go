package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/reviewrules"
)

func (s *server) ListReviewRules(ctx context.Context, _ ListReviewRulesRequestObject) (ListReviewRulesResponseObject, error) {
	out := ReviewRuleList{Rules: []ReviewRule{}, Most: reviewrules.Most}
	err := s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		all, err := reviewrules.List(ctx, tx)
		for _, rule := range all {
			out.Rules = append(out.Rules, ReviewRule{Id: rule.ID, Text: rule.Text})
		}
		return err
	})
	return ListReviewRules200JSONResponse(out), err
}

// ruleChange runs one change as an admin and logs that it was made, never the words.
func (s *server) ruleChange(ctx context.Context, action string, id uuid.UUID, change func(pgx.Tx) (done bool, err error)) error {
	return s.db.Write(ctx, who(ctx), func(tx pgx.Tx) error {
		var admin bool
		if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&admin); err != nil {
			return err
		}
		if !admin {
			return rpcerr.ErrNotFound
		}
		done, err := change(tx)
		if err != nil || !done {
			return err
		}
		return activity.Note(ctx, tx, nil, action, map[string]any{"rule_id": id})
	})
}

func (s *server) AddReviewRule(ctx context.Context, r AddReviewRuleRequestObject) (AddReviewRuleResponseObject, error) {
	text, err := clean(&r.Body.Text, 200, true)
	if err != nil || r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	return AddReviewRule204Response{}, s.ruleChange(ctx, "firm.review_rule_added", r.Body.Id, func(tx pgx.Tx) (bool, error) {
		firm := who(ctx).FirmID()
		// One at a time for each firm, so two admins cannot both take the last place.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('review_rules'||$1::text, 0))`, firm); err != nil {
			return false, err
		}
		all, err := reviewrules.List(ctx, tx)
		if err != nil {
			return false, err
		}
		for _, rule := range all {
			if rule.ID == r.Body.Id {
				return false, nil // the same request again
			}
		}
		if len(all) >= reviewrules.Most {
			return false, errInvalid
		}
		_, err = tx.Exec(ctx, `INSERT INTO core.review_rules (id,firm_id,text) VALUES ($1,$2,$3)`, r.Body.Id, firm, text)
		return true, err
	})
}

func (s *server) ChangeReviewRule(ctx context.Context, r ChangeReviewRuleRequestObject) (ChangeReviewRuleResponseObject, error) {
	text, err := clean(&r.Body.Text, 200, true)
	if err != nil {
		return nil, errInvalid
	}
	return ChangeReviewRule204Response{}, s.ruleChange(ctx, "firm.review_rule_changed", r.RuleId, func(tx pgx.Tx) (bool, error) {
		return true, one(tx.Exec(ctx, `UPDATE core.review_rules SET text=$2 WHERE id=$1`, r.RuleId, text))
	})
}

func (s *server) DeleteReviewRule(ctx context.Context, r DeleteReviewRuleRequestObject) (DeleteReviewRuleResponseObject, error) {
	return DeleteReviewRule204Response{}, s.ruleChange(ctx, "firm.review_rule_removed", r.RuleId, func(tx pgx.Tx) (bool, error) {
		return true, one(tx.Exec(ctx, `DELETE FROM core.review_rules WHERE id=$1`, r.RuleId))
	})
}
