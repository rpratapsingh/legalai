// Package people holds the admin's steps for the firm's people, groups,
// password settings and user sync keys, and the owner's step for the groups on
// a matter.
//
// The database still decides who may: only a firm's admins change people,
// groups, password settings and sync keys, and only a matter's owner the groups
// on it. It also keeps an active admin in every firm, signs out anyone made
// inactive, never lets an admin change their own groups or one of our
// reviewers, and leaves a group the firm's directory keeps to user sync.
package people

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
)

// Admin answers rpcerr.ErrNotFound unless the person asking is an active admin.
func Admin(ctx context.Context, tx pgx.Tx) error {
	var yes bool
	if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&yes); err != nil {
		return err
	}
	if !yes {
		return rpcerr.ErrNotFound
	}
	return nil
}

// Add adds a person to the firm. An address is used by one person in all of
// legalAI, so one taken anywhere is refused.
func Add(ctx context.Context, tx pgx.Tx, id uuid.UUID, email, name string, admin bool) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.people (id, firm_id, email, name, is_admin) VALUES ($1, core.my_firm(), lower($2), $3, $4)`, id, email, name, admin); err != nil {
		return err // 23505: the address is taken
	}
	return activity.Note(ctx, tx, nil, "person.added", map[string]any{"person": id, "admin": admin})
}

// Change renames a person, makes them an admin or not, or makes them inactive,
// which signs them out everywhere. Someone inactive is never an admin, and the
// firm must keep one.
func Change(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string, admin, active bool) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	// Two admins cannot take away each other's rights at the same moment.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM core.firms WHERE id = core.my_firm() FOR UPDATE`); err != nil {
		return err
	}
	admin = admin && active
	// The keys to a Microsoft account go with the person, and none wait for their return.
	if _, err := tx.Exec(ctx, `DELETE FROM core.microsoft_accounts a USING core.people p WHERE a.firm_id = core.my_firm() AND a.person_id = $1 AND p.firm_id = a.firm_id AND p.id = a.person_id AND NOT (p.active AND $2)`, id, active); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `UPDATE core.people SET name = $2, is_admin = $3, active = $4 WHERE firm_id = core.my_firm() AND id = $1`, id, name, admin, active)
	if err != nil {
		return err // 23514: the firm would have no admin
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "person.changed", map[string]any{"person": id, "admin": admin, "active": active})
}

// Rules says whether the firm signs in with passwords, and whether it also asks
// for a code. A firm's own login turns passwords off. Admins only.
func Rules(ctx context.Context, tx pgx.Tx) (password, code bool, err error) {
	if err := Admin(ctx, tx); err != nil {
		return false, false, err
	}
	err = tx.QueryRow(ctx, `SELECT f.password_login AND NOT EXISTS (SELECT 1 FROM core.firm_logins l WHERE l.firm_id = f.id AND l.provider <> 'main'), f.password_code
		FROM core.firms f WHERE f.id = core.my_firm()`).Scan(&password, &code)
	return password, code, err
}

// SetCode asks everyone signing in with a password for a code too, or stops.
func SetCode(ctx context.Context, tx pgx.Tx, on bool) error {
	password, _, err := Rules(ctx, tx)
	if err != nil {
		return err
	}
	if !password {
		return rpcerr.ErrInvalid // the firm does not use passwords
	}
	done, err := tx.Exec(ctx, `UPDATE core.firms SET password_code = $1 WHERE id = core.my_firm() AND password_code <> $1`, on)
	if err != nil || done.RowsAffected() == 0 {
		return err
	}
	return activity.Note(ctx, tx, nil, "person.password_code", map[string]any{"in": on})
}

// Invite is logged before an invitation to choose a password is sent. It gives
// the address to send it to, and whether a code will be asked for too.
func Invite(ctx context.Context, tx pgx.Tx, person uuid.UUID) (address string, code bool, err error) {
	password, code, err := Rules(ctx, tx)
	if err != nil {
		return "", false, err
	}
	err = tx.QueryRow(ctx, `SELECT email FROM core.people WHERE firm_id = core.my_firm() AND id = $1 AND active AND NOT is_reviewer`, person).Scan(&address)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, rpcerr.ErrNotFound
	}
	if err != nil {
		return "", false, err
	}
	if !password {
		return "", false, rpcerr.ErrInvalid // the firm does not use passwords
	}
	return address, code, activity.Note(ctx, tx, nil, "person.invited", map[string]any{"person": person})
}

// SaveGroup adds a group or renames it.
func SaveGroup(ctx context.Context, tx pgx.Tx, id uuid.UUID, name string) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.groups (id, firm_id, name) VALUES ($1, core.my_firm(), $2) ON CONFLICT (firm_id, id) DO UPDATE SET name = EXCLUDED.name`, id, name); err != nil {
		return err
	}
	return activity.Note(ctx, tx, nil, "group.saved", map[string]any{"group": id})
}

// DeleteGroup deletes a group, unless the admin is in it or a wall in force
// names it. Lifted walls keep which group they named.
func DeleteGroup(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	var in bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = $1 AND person_id = core.me())`, id).Scan(&in); err != nil {
		return err
	}
	if in {
		return rpcerr.ErrInvalid // not now: another admin does this
	}
	done, err := tx.Exec(ctx, `DELETE FROM core.groups WHERE firm_id = core.my_firm() AND id = $1`, id)
	if err != nil {
		return err // 23503: a wall in force names it
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "group.deleted", map[string]any{"group": id})
}

// SetGroupMember puts a colleague in a group or takes them out. An admin never
// changes their own groups: another admin does.
func SetGroupMember(ctx context.Context, tx pgx.Tx, group, person uuid.UUID, in bool) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	var me uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT core.me()`).Scan(&me); err != nil {
		return err
	}
	if person == me {
		return rpcerr.ErrInvalid
	}
	var found uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM core.groups WHERE firm_id = core.my_firm() AND id = $1 FOR UPDATE`, group).Scan(&found); err != nil {
		return hidden(err)
	}
	var colleague bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.people WHERE firm_id = core.my_firm() AND id = $1 AND NOT is_reviewer)`, person).Scan(&colleague); err != nil {
		return err
	}
	if !colleague {
		return rpcerr.ErrNotFound
	}
	q := `DELETE FROM core.group_members WHERE firm_id = core.my_firm() AND group_id = $1 AND person_id = $2`
	if in {
		q = `INSERT INTO core.group_members (firm_id, group_id, person_id) VALUES (core.my_firm(), $1, $2) ON CONFLICT DO NOTHING`
	}
	if _, err := tx.Exec(ctx, q, group, person); err != nil {
		return err
	}
	return activity.Note(ctx, tx, nil, "group.member", map[string]any{"group": group, "person": person, "in": in})
}

// SetGroupRole gives a group a role on a matter, or takes it away when role is
// nil. Only the matter's owner may, and the matter must keep an owner.
func SetGroupRole(ctx context.Context, tx pgx.Tx, matter, group uuid.UUID, role *string) error {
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
	var err error
	if role == nil {
		_, err = tx.Exec(ctx, `DELETE FROM core.matter_groups WHERE firm_id = core.my_firm() AND matter_id = $1 AND group_id = $2`, matter, group)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO core.matter_groups (firm_id, matter_id, group_id, role) VALUES (core.my_firm(), $1, $2, $3)
			ON CONFLICT (firm_id, matter_id, group_id) DO UPDATE SET role = EXCLUDED.role`, matter, group, *role)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `SELECT core.needs_owner($1)`, matter); err != nil {
		return err
	}
	var word any
	if role != nil {
		word = activity.Word(*role)
	}
	return activity.Note(ctx, tx, &matter, "group.role", map[string]any{"group": group, "role": word})
}

// Key is a user sync key as an admin sees it: never the key or its hash.
type Key struct {
	ID        uuid.UUID
	CreatedBy string
	CreatedAt time.Time
	LastUsed  *time.Time
}

// Keys lists the sync keys still in use, newest first.
func Keys(ctx context.Context, tx pgx.Tx) ([]Key, error) {
	if err := Admin(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT k.id, coalesce(nullif(u.name, ''), u.email), k.created_at, k.last_used FROM core.sync_keys k
		JOIN core.people u ON u.firm_id = k.firm_id AND u.id = k.created_by WHERE k.firm_id = core.my_firm() AND k.revoked_at IS NULL ORDER BY k.created_at DESC`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (k Key, err error) {
		return k, row.Scan(&k.ID, &k.CreatedBy, &k.CreatedAt, &k.LastUsed)
	})
}

// AddKey keeps the hash of a new sync key. The key itself is shown once and
// never stored.
func AddKey(ctx context.Context, tx pgx.Tx, id uuid.UUID, hash []byte) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.sync_keys (id, firm_id, hash, created_by) VALUES ($1, core.my_firm(), $2, core.me())`, id, hash); err != nil {
		return err
	}
	return activity.Note(ctx, tx, nil, "sync.key_added", map[string]any{"key": id})
}

// RevokeKey stops a sync key from working.
func RevokeKey(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := Admin(ctx, tx); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `UPDATE core.sync_keys SET revoked_at = now() WHERE firm_id = core.my_firm() AND id = $1 AND revoked_at IS NULL`, id)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "sync.key_revoked", map[string]any{"key": id})
}

func hidden(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	return err
}
