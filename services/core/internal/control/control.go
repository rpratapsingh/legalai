// Package control holds what an admin does to keep matters apart and kept:
// ethical walls and legal holds. These used to be the database functions
// core.add_wall, core.lift_wall, core.list_walls, core.wall_targets,
// core.place_hold, core.lift_hold and core.list_holds.
//
// The database still holds the rules, whatever this code sends
// (core.keep_control_rules and the row rules): only an active admin puts up or
// lifts a wall, never one against themselves, and never on a client or matter
// walled from them; lifting a hold takes two admins. A hold takes its names
// from the database (core.fill_hold). Reading the activity log stays the
// database function core.read_log, which hides from an admin every entry about a
// matter walled from them; core.kept_out and core.log_decision stay too.
package control

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/people"
)

func yes(ctx context.Context, tx pgx.Tx, q string, args ...any) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, q, args...).Scan(&ok)
	return ok, err
}

// visible answers rpcerr.ErrNotFound unless the client or matter exists and is
// not walled from this admin. Exactly one of them is set.
func visible(ctx context.Context, tx pgx.Tx, client, matter *uuid.UUID) error {
	q, id := `SELECT EXISTS (SELECT 1 FROM core.admin_clients WHERE id = $1 AND NOT restricted)`, client
	if matter != nil {
		q, id = `SELECT EXISTS (SELECT 1 FROM core.admin_matters WHERE id = $1 AND NOT restricted)`, matter
	}
	ok, err := yes(ctx, tx, q, id)
	if err == nil && !ok {
		err = rpcerr.ErrNotFound
	}
	return err
}

// Wall is an ethical wall as an admin sees it.
type Wall struct {
	ID                 uuid.UUID
	Person, Group      *uuid.UUID
	Who                string
	Client, Matter     *uuid.UUID
	Target, ClientName string
	Reason             string
	CreatedAt          time.Time
	CreatedBy          string
}

// Walls lists the walls standing, newest first, apart from walls against this
// admin and walls on what is walled from them.
func Walls(ctx context.Context, tx pgx.Tx) ([]Wall, error) {
	if err := people.Admin(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT w.id, w.person_id, w.group_id, coalesce(nullif(u.name, ''), u.email, g.name, ''), w.client_id, w.matter_id,
		coalesce(p.name, c.name), c.name, w.reason, w.created_at, coalesce(nullif(b.name, ''), b.email, '')
		FROM core.ethical_walls w
		LEFT JOIN core.people u ON u.firm_id = w.firm_id AND u.id = w.person_id
		LEFT JOIN core.groups g ON g.firm_id = w.firm_id AND g.id = w.group_id
		LEFT JOIN core.admin_matters p ON p.id = w.matter_id
		JOIN core.admin_clients c ON c.id = coalesce(w.client_id, p.client_id)
		LEFT JOIN core.people b ON b.firm_id = w.firm_id AND b.id = w.created_by
		WHERE w.lifted_at IS NULL ORDER BY w.created_at DESC, w.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (w Wall, err error) {
		return w, row.Scan(&w.ID, &w.Person, &w.Group, &w.Who, &w.Client, &w.Matter, &w.Target, &w.ClientName, &w.Reason, &w.CreatedAt, &w.CreatedBy)
	})
}

// NewWall is a wall to put up: one person or group, one client or matter.
type NewWall struct {
	ID             uuid.UUID
	Person, Group  *uuid.UUID
	Client, Matter *uuid.UUID
	Reason         string
}

// AddWall puts up a wall. It applies at once, also to open pages and running work.
func AddWall(ctx context.Context, tx pgx.Tx, w NewWall) error {
	if err := people.Admin(ctx, tx); err != nil {
		return err
	}
	if mine, err := yes(ctx, tx, `SELECT core.against_me($1, $2)`, w.Person, w.Group); err != nil || mine {
		if mine {
			err = rpcerr.ErrInvalid // another admin does this
		}
		return err
	}
	if err := visible(ctx, tx, w.Client, w.Matter); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.ethical_walls (id, firm_id, person_id, group_id, client_id, matter_id, reason, created_by)
		VALUES ($1, core.my_firm(), $2, $3, $4, $5, $6, core.me())`, w.ID, w.Person, w.Group, w.Client, w.Matter, w.Reason); err != nil {
		return err
	}
	return activity.Note(ctx, tx, w.Matter, "wall.added", map[string]any{"wall": w.ID, "person": w.Person, "group": w.Group, "client": w.Client})
}

// LiftWall lifts a wall. One against this admin, or on what is walled from them,
// is not found.
func LiftWall(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := people.Admin(ctx, tx); err != nil {
		return err
	}
	var person, group, client, matter *uuid.UUID
	err := tx.QueryRow(ctx, `UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = $1 AND lifted_at IS NULL
		RETURNING person_id, group_id, client_id, matter_id`, id).Scan(&person, &group, &client, &matter)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	if err != nil {
		return err
	}
	return activity.Note(ctx, tx, matter, "wall.lifted", map[string]any{"wall": id, "person": person, "group": group, "client": client})
}

// Target is a client or matter a wall can cover, found by name.
type Target struct {
	Client, Matter   *uuid.UUID
	Name, ClientName string
}

// Targets finds up to 20 clients and matters whose name holds the text, clients
// first. The admin learns nothing else about them.
func Targets(ctx context.Context, tx pgx.Tx, text string) ([]Target, error) {
	if err := people.Admin(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT x.client, x.matter, x.name, x.client_name FROM (
			SELECT c.id AS client, NULL::uuid AS matter, c.name, c.name AS client_name FROM core.admin_clients c WHERE NOT c.restricted
			UNION ALL SELECT NULL, m.id, m.name, m.client FROM core.admin_matters m WHERE NOT m.restricted) x
		WHERE strpos(lower(x.name), lower($1)) > 0
		ORDER BY x.matter IS NOT NULL, lower(x.name), lower(x.client_name), x.client, x.matter LIMIT 20`, text)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t Target, err error) {
		return t, row.Scan(&t.Client, &t.Matter, &t.Name, &t.ClientName)
	})
}

// Hold is a legal hold as an admin sees it.
type Hold struct {
	ID               uuid.UUID
	Client, Matter   *uuid.UUID
	Name, ClientName string
	Reason, PlacedBy string
	PlacedAt         time.Time
	LiftAskedBy      *string
	Mine             bool // this admin asked to lift it
}

// Holds lists the holds in place, newest first, apart from those on what is
// walled from this admin.
func Holds(ctx context.Context, tx pgx.Tx) ([]Hold, error) {
	if err := people.Admin(ctx, tx); err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT h.id, h.client_id, h.matter_id, h.name, h.client, h.reason, coalesce(nullif(a.name, ''), a.email, ''), h.placed_at,
		coalesce(nullif(b.name, ''), b.email), coalesce(h.lift_asked_by = core.me(), false)
		FROM core.legal_holds h
		LEFT JOIN core.people a ON a.firm_id = h.firm_id AND a.id = h.placed_by
		LEFT JOIN core.people b ON b.firm_id = h.firm_id AND b.id = h.lift_asked_by
		WHERE h.lifted_at IS NULL ORDER BY h.placed_at DESC, h.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (h Hold, err error) {
		return h, row.Scan(&h.ID, &h.Client, &h.Matter, &h.Name, &h.ClientName, &h.Reason, &h.PlacedBy, &h.PlacedAt, &h.LiftAskedBy, &h.Mine)
	})
}

// PlaceHold places a legal hold on a client or a matter. It blocks every step of
// deleting it. Once erasing has begun it is too late, and refused.
func PlaceHold(ctx context.Context, tx pgx.Tx, id uuid.UUID, client, matter *uuid.UUID, reason string) error {
	if err := people.Admin(ctx, tx); err != nil {
		return err
	}
	if err := visible(ctx, tx, client, matter); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.legal_holds (id, firm_id, client_id, matter_id, reason, placed_by) VALUES ($1, core.my_firm(), $2, $3, $4, core.me())`,
		id, client, matter, reason); err != nil {
		return err
	}
	return activity.Note(ctx, tx, matter, "hold.placed", map[string]any{"hold": id, "client": client})
}

// LiftHold takes two admins: the first asks, and another lifts it.
func LiftHold(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if err := people.Admin(ctx, tx); err != nil {
		return err
	}
	var client, matter, asked *uuid.UUID
	var mine bool
	err := tx.QueryRow(ctx, `SELECT client_id, matter_id, lift_asked_by, coalesce(lift_asked_by = core.me(), false) FROM core.legal_holds
		WHERE id = $1 AND lifted_at IS NULL FOR UPDATE`, id).Scan(&client, &matter, &asked, &mine)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound
	}
	if err != nil {
		return err
	}
	action := "hold.lifted"
	switch {
	case asked == nil:
		action = "hold.lift_asked"
		_, err = tx.Exec(ctx, `UPDATE core.legal_holds SET lift_asked_by = core.me(), lift_asked_at = now() WHERE id = $1`, id)
	case mine:
		return rpcerr.ErrInvalid // another admin does this
	default:
		_, err = tx.Exec(ctx, `UPDATE core.legal_holds SET lifted_by = core.me(), lifted_at = now() WHERE id = $1`, id)
	}
	if err != nil {
		return err
	}
	return activity.Note(ctx, tx, matter, action, map[string]any{"hold": id, "client": client})
}
