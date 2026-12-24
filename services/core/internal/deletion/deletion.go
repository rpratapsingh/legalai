// Package deletion holds the trash and the requests to delete a matter: an
// editor trashes and restores files, an owner asks for a matter to be deleted
// or takes it back, an admin decides, and whoever owned a matter brings it back
// from the trash before it is erased. These used to be the database functions
// core.trash_file, core.restore_file, core.ask_deletion, core.withdraw_deletion,
// core.decide_deletion, core.restore_matter, core.deletion_of, core.my_trash,
// core.list_deletions and core.set_trash_days.
//
// The database still holds the rules, whatever this code sends
// (core.keep_deletion_rules): only those people take those steps, an admin
// never decides on their own request or on a matter walled from them, and
// nothing goes to the trash while a legal hold applies. It fills in the
// matter's and client's names itself, and closes a matter in the trash at once.
// Erasing what is due stays in services/core/internal/work.
package deletion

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

func yes(ctx context.Context, tx pgx.Tx, q string, args ...any) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, q, args...).Scan(&ok)
	return ok, err
}

// held answers rpcerr.ErrInUse when a legal hold covers the matter.
func held(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	ok, err := yes(ctx, tx, `SELECT core.held(m.firm_id, m.client_id, m.id) FROM core.matters m WHERE m.firm_id = core.my_firm() AND m.id = $1`, matter)
	if err != nil {
		return err
	}
	if ok {
		return rpcerr.ErrInUse
	}
	return nil
}

// TrashFile moves a file to the trash. It is gone from every list, search and
// source at once, and erased when the firm's days in the trash are over.
func TrashFile(ctx context.Context, tx pgx.Tx, matter, file uuid.UUID) error {
	if ok, err := yes(ctx, tx, `SELECT core.can_edit($1)`, matter); err != nil || !ok {
		return orHidden(err)
	}
	if _, err := tx.Exec(ctx, `SELECT core.lock_for_change($1)`, matter); err != nil {
		return err
	}
	// Trashing it again changes nothing. A file in the trash is hidden from the
	// row rules, so this asks the trash first.
	if again, err := yes(ctx, tx, `SELECT EXISTS (SELECT 1 FROM core.deletions WHERE firm_id = core.my_firm() AND matter_id = $1 AND file_id = $2 AND state IN ('trash', 'erasing'))`, matter, file); err != nil || again {
		return err
	}
	if ok, err := yes(ctx, tx, `SELECT EXISTS (SELECT 1 FROM core.files WHERE firm_id = core.my_firm() AND matter_id = $1 AND id = $2)`, matter, file); err != nil || !ok {
		return orHidden(err)
	}
	if err := held(ctx, tx, matter); err != nil {
		return err
	}
	// Out of its folder, so the folder can be deleted. First: once in the trash,
	// the row rules hide the file. Both happen together or not at all.
	if _, err := tx.Exec(ctx, `UPDATE core.files SET folder_id = NULL WHERE firm_id = core.my_firm() AND id = $1`, file); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO core.deletions (firm_id, matter_id, file_id, state, asked_by) VALUES (core.my_firm(), $1, $2, 'trash', core.me())`, matter, file); err != nil {
		return err
	}
	return activity.Note(ctx, tx, &matter, "file.trashed", map[string]any{"file": file})
}

// RestoreFile brings a file back from the trash.
func RestoreFile(ctx context.Context, tx pgx.Tx, matter, file uuid.UUID) error {
	if ok, err := yes(ctx, tx, `SELECT core.can_edit($1)`, matter); err != nil || !ok {
		return orHidden(err)
	}
	done, err := tx.Exec(ctx, `UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND matter_id = $1 AND file_id = $2 AND state = 'trash'`, matter, file)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, &matter, "file.restored", map[string]any{"file": file})
}

// Ask asks an admin to delete the matter. Asking again changes nothing.
func Ask(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	if ok, err := yes(ctx, tx, `SELECT core.is_owner($1)`, matter); err != nil || !ok {
		return orHidden(err)
	}
	if _, err := tx.Exec(ctx, `SELECT core.lock_for_change($1)`, matter); err != nil {
		return err
	}
	if err := held(ctx, tx, matter); err != nil {
		return err
	}
	done, err := tx.Exec(ctx, `INSERT INTO core.deletions (firm_id, matter_id, state, asked_by) VALUES (core.my_firm(), $1, 'asked', core.me()) ON CONFLICT DO NOTHING`, matter)
	if err != nil || done.RowsAffected() == 0 {
		return err // asked already
	}
	return activity.Note(ctx, tx, &matter, "deletion.asked", nil)
}

// Withdraw takes back a request nobody has decided on yet.
func Withdraw(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	if ok, err := yes(ctx, tx, `SELECT core.is_owner($1)`, matter); err != nil || !ok {
		return orHidden(err)
	}
	done, err := tx.Exec(ctx, `UPDATE core.deletions SET state = 'withdrawn' WHERE firm_id = core.my_firm() AND matter_id = $1 AND file_id IS NULL AND state = 'asked'`, matter)
	if err != nil || done.RowsAffected() == 0 {
		return err
	}
	return activity.Note(ctx, tx, &matter, "deletion.withdrawn", nil)
}

// Decide approves a request, which closes the matter and starts its days in the
// trash, or refuses it. Another admin than the one who asked decides.
func Decide(ctx context.Context, tx pgx.Tx, id uuid.UUID, approve bool) error {
	if ok, err := yes(ctx, tx, `SELECT core.am_admin()`); err != nil || !ok {
		return orHidden(err)
	}
	var matter uuid.UUID
	var mine bool
	err := tx.QueryRow(ctx, `SELECT matter_id, asked_by = core.me() FROM core.deletions WHERE firm_id = core.my_firm() AND id = $1 AND file_id IS NULL AND state = 'asked'`, id).
		Scan(&matter, &mine)
	if errors.Is(err, pgx.ErrNoRows) {
		return rpcerr.ErrNotFound // also when the matter is walled from this admin
	}
	if err != nil {
		return err
	}
	if mine {
		return rpcerr.ErrInvalid // another admin does this
	}
	if _, err := tx.Exec(ctx, `SELECT core.lock_for_change($1)`, matter); err != nil {
		return err
	}
	state, action := "refused", "deletion.refused"
	if approve {
		// The admin may not see the matter itself; the request says where it is.
		on, err := yes(ctx, tx, `SELECT core.held(firm_id, client_id, matter_id) FROM core.deletions WHERE id = $1`, id)
		if err != nil {
			return err
		}
		if on {
			return rpcerr.ErrInUse
		}
		state, action = "trash", "deletion.approved"
	}
	done, err := tx.Exec(ctx, `UPDATE core.deletions SET state = $2, decided_by = core.me(), decided_at = now(),
		erase_after = CASE WHEN $2 = 'trash' THEN now() + (SELECT make_interval(days => trash_days) FROM core.firms WHERE id = core.my_firm()) END
		WHERE id = $1 AND state = 'asked'`, id, state)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, &matter, action, nil)
}

// RestoreMatter brings a matter back from the trash. Whoever owned it may.
func RestoreMatter(ctx context.Context, tx pgx.Tx, matter uuid.UUID) error {
	if ok, err := yes(ctx, tx, `SELECT core.owns_in_trash($1)`, matter); err != nil || !ok {
		return orHidden(err)
	}
	done, err := tx.Exec(ctx, `UPDATE core.deletions SET state = 'restored' WHERE firm_id = core.my_firm() AND matter_id = $1 AND file_id IS NULL AND state = 'trash'`, matter)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, &matter, "deletion.restored", nil)
}

// State is what the owner sees of a matter's deletion.
type State struct {
	Held      bool
	AskedBy   *string
	AskedAt   *time.Time
	TrashDays int
}

// Of says, for the matter's owner, whether it may be deleted and who asked.
func Of(ctx context.Context, tx pgx.Tx, matter uuid.UUID) (State, error) {
	var s State
	err := tx.QueryRow(ctx, `SELECT core.held(p.firm_id, p.client_id, p.id), coalesce(nullif(u.name, ''), u.email), d.asked_at, f.trash_days
		FROM core.matters p JOIN core.firms f ON f.id = p.firm_id
		LEFT JOIN core.deletions d ON d.firm_id = p.firm_id AND d.matter_id = p.id AND d.file_id IS NULL AND d.state = 'asked'
		LEFT JOIN core.people u ON u.firm_id = d.firm_id AND u.id = d.asked_by
		WHERE p.firm_id = core.my_firm() AND p.id = $1 AND core.is_owner($1)`, matter).Scan(&s.Held, &s.AskedBy, &s.AskedAt, &s.TrashDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, rpcerr.ErrNotFound
	}
	return s, err
}

// Trashed is one of the person's matters in the trash.
type Trashed struct {
	Matter       uuid.UUID
	Name, Client string
	EraseAfter   time.Time
}

// MyTrash lists the matters in the trash that the person owned, soonest erased first.
func MyTrash(ctx context.Context, tx pgx.Tx) ([]Trashed, error) {
	rows, err := tx.Query(ctx, `SELECT matter_id, matter, client, erase_after FROM core.deletions
		WHERE firm_id = core.my_firm() AND file_id IS NULL AND state = 'trash' AND core.owns_in_trash(matter_id) ORDER BY erase_after`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (t Trashed, err error) {
		return t, row.Scan(&t.Matter, &t.Name, &t.Client, &t.EraseAfter)
	})
}

// Record is one line of the admin's list of deletions.
type Record struct {
	ID                      uuid.UUID
	State                   string
	IsFile                  bool
	Matter, Client, AskedBy string
	AskedAt                 time.Time
	Mine                    bool
	DecidedBy               *string
	DecidedAt, EraseAfter   *time.Time
	ErasedAt                *time.Time
	Held                    bool
	Counts                  json.RawMessage
}

// List shows an admin the matters asked for, in the trash or erased, and the
// files erased, newest first; never one walled from them. Admins only.
func List(ctx context.Context, tx pgx.Tx) ([]Record, error) {
	if ok, err := yes(ctx, tx, `SELECT core.am_admin()`); err != nil || !ok {
		return nil, orHidden(err)
	}
	rows, err := tx.Query(ctx, `SELECT d.id, d.state, d.file_id IS NOT NULL, d.matter, d.client, coalesce(coalesce(nullif(a.name, ''), a.email), ''), d.asked_at, d.asked_by = core.me(),
		coalesce(nullif(b.name, ''), b.email), d.decided_at, d.erase_after, d.erased_at, core.held(d.firm_id, d.client_id, d.matter_id), d.counts
		FROM core.deletions d LEFT JOIN core.people a ON a.firm_id = d.firm_id AND a.id = d.asked_by LEFT JOIN core.people b ON b.firm_id = d.firm_id AND b.id = d.decided_by
		WHERE d.firm_id = core.my_firm() AND (d.file_id IS NULL AND d.state IN ('asked', 'trash', 'erasing', 'erased') OR d.state = 'erased')
		AND NOT core.walled(d.firm_id, core.me(), d.client_id, d.matter_id)
		ORDER BY d.erased_at DESC NULLS FIRST, d.asked_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (r Record, err error) {
		return r, row.Scan(&r.ID, &r.State, &r.IsFile, &r.Matter, &r.Client, &r.AskedBy, &r.AskedAt, &r.Mine, &r.DecidedBy, &r.DecidedAt, &r.EraseAfter, &r.ErasedAt, &r.Held, &r.Counts)
	})
}

// SetTrashDays sets how long the firm keeps things in the trash, 1 to 365 days.
func SetTrashDays(ctx context.Context, tx pgx.Tx, days int) error {
	done, err := tx.Exec(ctx, `UPDATE core.firms SET trash_days = $1 WHERE id = core.my_firm()`, days)
	if err != nil {
		return err // 23514: not between 1 and 365
	}
	if done.RowsAffected() != 1 { // the row rules let only an admin change it
		return rpcerr.ErrNotFound
	}
	return activity.Note(ctx, tx, nil, "deletion.days", map[string]any{"days": days})
}

func orHidden(err error) error {
	if err != nil {
		return err
	}
	return rpcerr.ErrNotFound
}
