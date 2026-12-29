// Package matters creates matters, changes who is on them, and lists for an
// admin the matters nobody owns.
//
// The database still decides who may: a person creates a matter only for a
// client they may see, and becomes its owner by a trigger; only an owner
// changes its members; and a matter must always keep an owner
// (core.needs_owner). An admin names a new owner through core.give_owner,
// because they may not read the matter they act on.
package matters

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// Matter is a new matter, its words already checked.
type Matter struct {
	ID, Client                        uuid.UUID
	Name, Kind, Opposing, Court, Case string
	Details
}

// Details are what a lawyer adds about a matter beyond its name and client. In a
// change, a nil field is left as it is.
type Details struct {
	Goal, Number, About, Side *string
	Areas                     []string
}

// Create adds the matter with the person as its owner. It says whether the
// opposing party may be one of the firm's clients, without saying which.
func Create(ctx context.Context, tx pgx.Tx, m Matter) (possibleConflict bool, err error) {
	if m.Areas == nil {
		m.Areas = []string{}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.matters (id, firm_id, client_id, name, kind, opposing_party, court, case_number, client_goal, practice_areas, matter_number, description, our_side)
		VALUES ($1, core.my_firm(), $2, $3, $4, $5, $6, $7, coalesce($8, ''), $9, coalesce($10, ''), coalesce($11, ''), coalesce($12, ''))`,
		m.ID, m.Client, m.Name, m.Kind, m.Opposing, m.Court, m.Case, m.Goal, m.Areas, m.Number, m.About, m.Side); err != nil {
		return false, err // the row rules: not a client this person may see
	}
	if err := tx.QueryRow(ctx, `SELECT core.possible_conflict($1, $2)`, m.Client, m.Opposing).Scan(&possibleConflict); err != nil {
		return false, err
	}
	return possibleConflict, activity.Note(ctx, tx, &m.ID, "matter.created", map[string]any{"possible_conflict": possibleConflict})
}

// Change saves what an editor changed about an active matter. Opposing party,
// court and case number may change with the rest.
func Change(ctx context.Context, tx pgx.Tx, matter uuid.UUID, opposing, court, number *string, d Details) error {
	done, err := tx.Exec(ctx, `UPDATE core.matters SET opposing_party = coalesce($2, opposing_party), court = coalesce($3, court), case_number = coalesce($4, case_number),
		client_goal = coalesce($5, client_goal), practice_areas = coalesce($6, practice_areas), matter_number = coalesce($7, matter_number),
		description = coalesce($8, description), our_side = coalesce($9, our_side)
		WHERE firm_id = core.my_firm() AND id = $1 AND status = 'active'`, matter, opposing, court, number, d.Goal, d.Areas, d.Number, d.About, d.Side)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 { // not an editor, or not active
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, &matter, "matter.edited", nil)
}

// SetMember gives a colleague a role on the matter, changes it, or takes them
// off when role is nil. Only the matter's owner may, and it must keep one.
func SetMember(ctx context.Context, tx pgx.Tx, matter, person uuid.UUID, role *string) error {
	// The same lock every change of access takes, so two changes cannot both
	// take away the last owner.
	if _, err := tx.Exec(ctx, `SELECT core.lock_for_change($1)`, matter); err != nil {
		return err
	}
	var owner bool
	if err := tx.QueryRow(ctx, `SELECT core.is_owner($1)`, matter).Scan(&owner); err != nil {
		return err
	}
	if !owner {
		return rpcerr.ErrNotFound
	}
	if role == nil {
		if _, err := tx.Exec(ctx, `DELETE FROM core.matter_members WHERE firm_id = core.my_firm() AND matter_id = $1 AND person_id = $2`, matter, person); err != nil {
			return err
		}
	} else {
		var active bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = $1 AND active)`, person).Scan(&active); err != nil {
			return err
		}
		if !active {
			return rpcerr.ErrInvalid // no such person
		}
		if _, err := tx.Exec(ctx, `INSERT INTO core.matter_members (firm_id, matter_id, person_id, role) VALUES (core.my_firm(), $1, $2, $3)
			ON CONFLICT (firm_id, matter_id, person_id) DO UPDATE SET role = EXCLUDED.role`, matter, person, *role); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `SELECT core.needs_owner($1)`, matter); err != nil {
		return err
	}
	var word any
	if role != nil {
		word = activity.Word(*role)
	}
	return activity.Note(ctx, tx, &matter, "member.changed", map[string]any{"person": person, "role": word})
}

// Orphan is a matter with nobody left to own it.
type Orphan struct {
	ID           uuid.UUID
	Name, Client string
}

// WithoutOwner lists, for an admin, the matters nobody owns: not those behind
// a wall against the admin, and not those in the trash. Anyone else gets
// rpcerr.ErrNotFound.
func WithoutOwner(ctx context.Context, tx pgx.Tx) ([]Orphan, error) {
	var admin bool
	if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&admin); err != nil {
		return nil, err
	}
	if !admin {
		return nil, rpcerr.ErrNotFound
	}
	rows, err := tx.Query(ctx, `SELECT id, name, client FROM core.admin_matters WHERE NOT has_owner AND NOT restricted AND NOT in_trash ORDER BY lower(client), lower(name)`)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (o Orphan, err error) { return o, row.Scan(&o.ID, &o.Name, &o.Client) })
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return out, err
}
