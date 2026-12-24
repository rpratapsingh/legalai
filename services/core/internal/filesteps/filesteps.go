// Package filesteps holds the steps a lawyer takes on a file that is locked with a
// password or is a copy of another file in its matter. They used to be the
// database functions core.file_unlocked, core.file_locked_again, core.read_copy
// and core.copy_again.
//
// Each runs as the person, so the row rules decide whether they may: the file
// must be in their firm, in a matter they may edit, and not in the trash. Core
// may change a file's status and these few columns, never its firm or matter.
// A file nobody may change answers rpcerr.ErrNotFound, the same as a missing one.
//
// The steps of the reading job itself stay in the database: core.file_job,
// core.file_progress and core.file_fingerprint (services/core/internal/filejobs).
package filesteps

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/rpcerr"
)

// Unlocked records that the reader opened a locked file with the person's
// password: it is checked again from the start, as theirs, and the count of
// tries starts over. bytes is the size of the unlocked copy.
func Unlocked(ctx context.Context, tx pgx.Tx, matter, file uuid.UUID, bytes int64) error {
	done, err := tx.Exec(ctx, `UPDATE core.files SET status = 'checking', bytes = $3, unlocked_by = core.me(), password_tries = 0, password_tries_from = NULL
		WHERE firm_id = core.my_firm() AND matter_id = $1 AND id = $2 AND status = 'needs_password'`, matter, file, bytes)
	if err != nil {
		return err
	}
	if done.RowsAffected() != 1 {
		return rpcerr.ErrNotFound
	}
	return nil
}

// LockedAgain undoes Unlocked when its reading could not be started, so the
// person can try again. It changes nothing if the reading has moved on.
func LockedAgain(ctx context.Context, tx pgx.Tx, file uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE core.files SET status = 'needs_password'
		WHERE firm_id = core.my_firm() AND id = $1 AND status = 'checking' AND unlocked_by = core.me()`, file)
	return err
}

// ReadCopy makes a file marked as a copy into a file to read on its own, in an
// active matter. It returns the file it was a copy of, for CopyAgain.
func ReadCopy(ctx context.Context, tx pgx.Tx, matter, file uuid.UUID) (was *uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `SELECT f.same_as FROM core.files f JOIN core.matters m ON m.firm_id = f.firm_id AND m.id = f.matter_id
		WHERE f.firm_id = core.my_firm() AND f.matter_id = $1 AND f.id = $2 AND f.status = 'duplicate' AND m.status = 'active'
		FOR UPDATE OF f`, matter, file).Scan(&was)
	if err == pgx.ErrNoRows {
		return nil, rpcerr.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	done, err := tx.Exec(ctx, `UPDATE core.files SET status = 'checking', same_as = NULL WHERE firm_id = core.my_firm() AND id = $1 AND status = 'duplicate'`, file)
	if err != nil {
		return nil, err
	}
	if done.RowsAffected() != 1 { // the row rules: not a matter this person may edit
		return nil, rpcerr.ErrNotFound
	}
	return was, nil
}

// CopyAgain undoes ReadCopy when its reading could not be started.
func CopyAgain(ctx context.Context, tx pgx.Tx, file uuid.UUID, sameAs *uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE core.files SET status = 'duplicate', same_as = $2 WHERE firm_id = core.my_firm() AND id = $1 AND status = 'checking'`, file, sameAs)
	return err
}
