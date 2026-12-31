package scim

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// The steps of user sync. They run as core_sync, in a transaction that
// core.sync_firm opened for one firm with a real key (see do), so the database
// lets them touch only that firm's people other than our reviewers, and only the
// groups its directory keeps.

// listPeople lists the firm's people, by address, with how many there are in all.
func listPeople(ctx context.Context, tx pgx.Tx, one *uuid.UUID, email, external *string, skip, limit int) (pgx.Rows, error) {
	return tx.Query(ctx, `SELECT u.id, coalesce(u.external_id, ''), u.email, u.name, u.active, count(*) OVER () FROM core.people u
		WHERE u.firm_id = core.my_firm() AND NOT u.is_reviewer AND ($1::uuid IS NULL OR u.id = $1) AND ($2::text IS NULL OR lower(u.email) = lower($2))
		AND ($3::text IS NULL OR u.external_id = $3) ORDER BY u.email, u.id OFFSET $4 LIMIT $5`, one, email, external, skip, limit)
}

// listGroups lists the groups the directory keeps, by name, with their members.
func listGroups(ctx context.Context, tx pgx.Tx, one *uuid.UUID, name, external *string, skip, limit int) (pgx.Rows, error) {
	return tx.Query(ctx, `SELECT g.id, coalesce(g.external_id, ''), g.name,
		ARRAY(SELECT m.person_id FROM core.group_members m WHERE m.firm_id = g.firm_id AND m.group_id = g.id ORDER BY m.person_id), count(*) OVER ()
		FROM core.groups g WHERE g.firm_id = core.my_firm() AND g.synced AND ($1::uuid IS NULL OR g.id = $1) AND ($2::text IS NULL OR lower(g.name) = lower($2))
		AND ($3::text IS NULL OR g.external_id = $3) ORDER BY lower(g.name), g.id OFFSET $4 LIMIT $5`, one, name, external, skip, limit)
}

// savePerson adds a person, or saves one the directory already sent. Someone
// made inactive, or given another address, is signed out everywhere, and an
// inactive person is no admin. The address must be of one of the firm's logins,
// when it has any, and is used by one person in all of legalAI.
func savePerson(ctx context.Context, tx pgx.Tx, who *uuid.UUID, external, email, name string, active bool) (uuid.UUID, error) {
	email = strings.ToLower(email)
	_, domain, _ := strings.Cut(email, "@")
	var wrong bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = core.my_firm())
		AND NOT EXISTS (SELECT 1 FROM core.firm_logins WHERE firm_id = core.my_firm() AND domain = $1)`, domain).Scan(&wrong); err != nil {
		return uuid.Nil, err
	}
	if wrong {
		return uuid.Nil, rpcerr.ErrInvalid // not an address of this firm
	}
	if who == nil {
		id := uuid.New()
		if _, err := tx.Exec(ctx, `INSERT INTO core.people (id, firm_id, email, name, active, external_id, synced) VALUES ($1, core.my_firm(), $2, $3, $4, nullif($5, ''), true)`,
			id, email, name, active, external); err != nil {
			return uuid.Nil, err // 23505: the address is taken
		}
		return id, activity.Note(ctx, tx, nil, "sync.person", map[string]any{"person": id, "active": active})
	}
	var oldEmail, oldName string
	var wasActive bool
	err := tx.QueryRow(ctx, `SELECT email, name, active FROM core.people WHERE firm_id = core.my_firm() AND id = $1 AND NOT is_reviewer FOR UPDATE`, *who).
		Scan(&oldEmail, &oldName, &wasActive)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, rpcerr.ErrNotFound
	}
	if err != nil {
		return uuid.Nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE core.people SET email = $2, name = $3, active = $4, is_admin = is_admin AND $4, external_id = nullif($5, ''), synced = true
		WHERE firm_id = core.my_firm() AND id = $1`, *who, email, name, active, external); err != nil {
		return uuid.Nil, err
	}
	if !active || !wasActive || strings.ToLower(oldEmail) != email {
		if _, err := tx.Exec(ctx, `DELETE FROM core.sessions WHERE firm_id = core.my_firm() AND person_id = $1`, *who); err != nil {
			return uuid.Nil, err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM core.microsoft_accounts WHERE firm_id = core.my_firm() AND person_id = $1`, *who); err != nil {
			return uuid.Nil, err
		}
	}
	if oldEmail == email && oldName == name && wasActive == active {
		return *who, nil // nothing worth an entry
	}
	return *who, activity.Note(ctx, tx, nil, "sync.person", map[string]any{"person": *who, "active": active})
}

// saveGroup adds a group the directory keeps, or renames one.
func saveGroup(ctx context.Context, tx pgx.Tx, which *uuid.UUID, external, name string) (uuid.UUID, error) {
	id := uuid.New()
	if which == nil {
		if _, err := tx.Exec(ctx, `INSERT INTO core.groups (id, firm_id, name, external_id, synced) VALUES ($1, core.my_firm(), $2, nullif($3, ''), true)`, id, name, external); err != nil {
			return uuid.Nil, err
		}
	} else {
		id = *which
		done, err := tx.Exec(ctx, `UPDATE core.groups SET name = $2, external_id = nullif($3, '') WHERE firm_id = core.my_firm() AND id = $1 AND synced`, id, name, external)
		if err != nil {
			return uuid.Nil, err
		}
		if done.RowsAffected() != 1 {
			return uuid.Nil, rpcerr.ErrNotFound
		}
	}
	return id, activity.Note(ctx, tx, nil, "sync.group", map[string]any{"group": id})
}

// lockGroup locks one of the directory's groups, or answers it is not found.
func lockGroup(ctx context.Context, tx pgx.Tx, group uuid.UUID) error {
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM core.groups WHERE firm_id = core.my_firm() AND id = $1 AND synced FOR UPDATE`, group).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	return err
}

// setMembers adds, removes or replaces who is in a group, and logs how many
// changed, if any did.
func setMembers(ctx context.Context, tx pgx.Tx, group uuid.UUID, people []uuid.UUID, how string) error {
	if err := lockGroup(ctx, tx, group); err != nil {
		return err
	}
	if how != "remove" {
		var missing bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($1::uuid[]) x WHERE NOT EXISTS
			(SELECT 1 FROM core.people u WHERE u.firm_id = core.my_firm() AND u.id = x AND NOT u.is_reviewer))`, people).Scan(&missing); err != nil {
			return err
		}
		if missing {
			return rpcerr.ErrInvalid // no such person
		}
	}
	var added, removed int64
	if how == "remove" || how == "replace" {
		q := `DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = $1 AND person_id = ANY ($2)`
		if how == "replace" {
			q = `DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = $1 AND person_id <> ALL ($2)`
		}
		done, err := tx.Exec(ctx, q, group, people)
		if err != nil {
			return err
		}
		removed = done.RowsAffected()
	}
	if how != "remove" {
		done, err := tx.Exec(ctx, `INSERT INTO core.group_members (firm_id, group_id, person_id)
			SELECT core.my_firm(), $1, x FROM (SELECT DISTINCT unnest($2::uuid[]) x ORDER BY 1) y ON CONFLICT DO NOTHING`, group, people)
		if err != nil {
			return err
		}
		added = done.RowsAffected()
	}
	if added+removed == 0 {
		return nil
	}
	return activity.Note(ctx, tx, nil, "sync.members", map[string]any{"group": group, "added": added, "removed": removed})
}

// deleteGroup deletes one of the directory's groups, unless a wall still uses it.
func deleteGroup(ctx context.Context, tx pgx.Tx, group uuid.UUID) error {
	if err := lockGroup(ctx, tx, group); err != nil {
		return err
	}
	var walled bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.ethical_walls WHERE firm_id = core.my_firm() AND group_id = $1 AND lifted_at IS NULL)`, group).Scan(&walled); err != nil {
		return err
	}
	if walled {
		return rpcerr.ErrInUse
	}
	// Walls that were lifted keep naming the group (core.keep_lifted_walls).
	if _, err := tx.Exec(ctx, `DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = $1`, group); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM core.groups WHERE firm_id = core.my_firm() AND id = $1`, group); err != nil {
		return err
	}
	return activity.Note(ctx, tx, nil, "sync.group_deleted", map[string]any{"group": group})
}
