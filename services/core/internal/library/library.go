// Package library holds the steps of the firm library: suggesting a version of
// a template, clause or playbook, withdrawing it, deciding on it, retiring an
// item, handing it to another owner, and marking who may approve. They used to
// be the database functions core.library_suggest, core.library_withdraw,
// core.library_decide, core.library_retire, core.library_owner and
// core.set_library_approver.
//
// The database still holds the rules, whatever this code does: core.may_suggest
// says who may add a version, core.keep_library_rules refuses a change by
// someone who may not make it, and a version's author can never decide on it.
// This package checks the same things first, so a person is told why.
package library

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// Version is one suggestion of an item's wording. Body is already checked.
type Version struct {
	Item, ID        uuid.UUID
	Kind            string
	Title, About    string
	Body            json.RawMessage
	FromMatter, New bool
}

// Suggest adds a version, and the item too when New is set. Sending the same
// version again changes nothing, so a retry is safe.
func Suggest(ctx context.Context, tx pgx.Tx, v Version) error {
	var again bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.library_versions WHERE id = $1 AND item_id = $2 AND made_by = core.me())`, v.ID, v.Item).Scan(&again); err != nil || again {
		return err
	}
	if v.New {
		if _, err := tx.Exec(ctx, `INSERT INTO core.library_items (id, firm_id, kind, owner_id) VALUES ($1, core.my_firm(), $2, core.me())`, v.Item, v.Kind); err != nil {
			return hidden(err)
		}
	}
	// Two suggestions at once must not take the same number.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('library ' || $1::text, 0))`, v.Item); err != nil {
		return err
	}
	var kind string
	var may bool
	err := tx.QueryRow(ctx, `SELECT core.may_suggest($1), coalesce((SELECT kind FROM core.library_items WHERE id = $1), $2)`, v.Item, v.Kind).Scan(&may, &kind)
	if err != nil {
		return err
	}
	if !may {
		return rpcerr.ErrNotFound
	}
	if kind != "" && kind != v.Kind {
		return rpcerr.ErrInvalid // a template cannot become a playbook
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.library_versions (id, firm_id, item_id, number, title, about, body, from_matter, made_by)
		SELECT $2, core.my_firm(), $1, coalesce(max(number), 0) + 1, $3, $4, $5, $6, core.me() FROM core.library_versions WHERE item_id = $1`,
		v.Item, v.ID, v.Title, v.About, v.Body, v.FromMatter); err != nil {
		return hidden(err)
	}
	return activity.Note(ctx, tx, nil, "library.suggested", map[string]any{"item": v.Item, "version": v.ID, "kind": activity.Word(v.Kind)})
}

// Withdraw takes back the person's own suggestion before anyone decides on it.
func Withdraw(ctx context.Context, tx pgx.Tx, version uuid.UUID) error {
	var item uuid.UUID
	err := tx.QueryRow(ctx, `UPDATE core.library_versions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND id = $1 AND made_by = core.me() AND state = 'suggested'
		RETURNING item_id`, version).Scan(&item)
	if err != nil {
		return hidden(err)
	}
	return activity.Note(ctx, tx, nil, "library.withdrawn", map[string]any{"item": item, "version": version})
}

// Decide approves or refuses a suggestion. Only an approver who did not write
// it may. An approval needs a day for its next review, after today, and never
// replaces a newer approved version.
func Decide(ctx context.Context, tx pgx.Tx, version uuid.UUID, approve bool, note string, reviewBy *time.Time, today time.Time) error {
	if ok, err := approver(ctx, tx); err != nil || !ok {
		return orHidden(err)
	}
	var item uuid.UUID
	var kind string
	var number, liveNumber int
	var mine bool
	// The item first, then the version, in the same order as every other step.
	if err := tx.QueryRow(ctx, `SELECT i.id, i.kind, coalesce((SELECT l.number FROM core.library_versions l WHERE l.id = i.live_version), 0)
		FROM core.library_items i JOIN core.library_versions v ON v.item_id = i.id WHERE v.id = $1 AND i.firm_id = core.my_firm() FOR UPDATE OF i`, version).
		Scan(&item, &kind, &liveNumber); err != nil {
		return hidden(err)
	}
	if err := tx.QueryRow(ctx, `SELECT number, made_by = core.me() FROM core.library_versions WHERE firm_id = core.my_firm() AND id = $1 AND state = 'suggested' FOR UPDATE`, version).
		Scan(&number, &mine); err != nil {
		return hidden(err)
	}
	switch {
	case mine:
		return rpcerr.ErrInvalid // someone else decides
	case approve && number < liveNumber:
		return rpcerr.ErrTaken // a newer version is approved
	case approve && (reviewBy == nil || !reviewBy.After(today)):
		return rpcerr.ErrInvalid // that day is over
	}
	state, action, day := "refused", "library.refused", (*time.Time)(nil)
	if approve {
		state, action, day = "approved", "library.approved", reviewBy
	}
	if _, err := tx.Exec(ctx, `UPDATE core.library_versions SET state = $2, decided_by = core.me(), decided_at = now(), note = $3, review_by = $4 WHERE id = $1`,
		version, state, note, day); err != nil {
		return err
	}
	if approve {
		if _, err := tx.Exec(ctx, `UPDATE core.library_items SET live_version = $2 WHERE id = $1`, item, version); err != nil {
			return err
		}
	}
	return activity.Note(ctx, tx, nil, action, map[string]any{"item": item, "version": version, "kind": activity.Word(kind)})
}

// Retire takes an approved item out of use, or brings it back. Approvers only.
func Retire(ctx context.Context, tx pgx.Tx, item uuid.UUID, on bool) error {
	if ok, err := approver(ctx, tx); err != nil || !ok {
		return orHidden(err)
	}
	done, err := tx.Exec(ctx, `UPDATE core.library_items SET retired_at = CASE WHEN $2 THEN coalesce(retired_at, now()) END
		WHERE firm_id = core.my_firm() AND id = $1 AND live_version IS NOT NULL`, item, on)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	action := "library.returned"
	if on {
		action = "library.retired"
	}
	return activity.Note(ctx, tx, nil, action, map[string]any{"item": item})
}

// SetOwner hands an item to another active colleague. Its owner or an
// approver may.
func SetOwner(ctx context.Context, tx pgx.Tx, item, person uuid.UUID) error {
	var may bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.library_items WHERE firm_id = core.my_firm() AND id = $1 AND (owner_id = core.me() OR core.is_library_approver()))`, item).Scan(&may); err != nil {
		return err
	}
	if !may {
		return rpcerr.ErrNotFound
	}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = $1 AND active AND NOT is_reviewer)`, person).Scan(&active); err != nil {
		return err
	}
	if !active {
		return rpcerr.ErrInvalid // no such person
	}
	if _, err := tx.Exec(ctx, `UPDATE core.library_items SET owner_id = $2 WHERE id = $1`, item, person); err != nil {
		return err
	}
	return activity.Note(ctx, tx, nil, "library.owner", map[string]any{"item": item, "person": person})
}

// SetApprover marks a colleague as someone who may approve library items, or
// takes the mark away. Admins only, and never for one of our reviewers.
func SetApprover(ctx context.Context, tx pgx.Tx, person uuid.UUID, on bool) error {
	done, err := tx.Exec(ctx, `UPDATE core.people SET is_library_approver = $2 WHERE firm_id = core.my_firm() AND id = $1 AND NOT is_reviewer`, person, on)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 { // the row rules let only an admin change it
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "person.approver", map[string]any{"person": person, "in": on})
}

func approver(ctx context.Context, tx pgx.Tx) (bool, error) {
	var yes bool
	err := tx.QueryRow(ctx, `SELECT core.is_library_approver()`).Scan(&yes)
	return yes, err
}

func orHidden(err error) error {
	if err != nil {
		return err
	}
	return rpcerr.ErrNotFound
}

// hidden turns "no row" into the answer for something that is not there.
func hidden(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	return err
}
