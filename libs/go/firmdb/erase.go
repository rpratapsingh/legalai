package firmdb

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Erased is what a deletion that is being erased covers: a whole matter, or one
// file of it when File is set.
type Erased struct {
	Firm, Matter uuid.UUID
	File         *uuid.UUID
}

// Beginner is a pool or a connection.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Erase runs fn in a transaction as role, a service's erasing role: one that
// logs in as no one and that the service becomes for this transaction only. The
// database lets it touch only rows of a matter while that matter, or one of its
// files, is being erased (core.erasing_in). found is false when the deletion is
// not being erased, and then fn does not run.
func Erase(ctx context.Context, db Beginner, role string, deletion uuid.UUID, fn func(pgx.Tx, Erased) error) (found bool, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE `+pgx.Identifier{role}.Sanitize()); err != nil {
			return err
		}
		var e Erased
		err := tx.QueryRow(ctx, `SELECT firm, matter, file FROM core.erasing($1)`, deletion).Scan(&e.Firm, &e.Matter, &e.File)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true
		return fn(tx, e)
	})
	return found, err
}

// Erase is Erase on the main database.
func (d *DB) Erase(ctx context.Context, role string, deletion uuid.UUID, fn func(pgx.Tx, Erased) error) (bool, error) {
	return Erase(ctx, d.write, role, deletion, fn)
}

// Begin starts a transaction on the main database with no identity, as
// BeforeSignIn does, so that DB can be given to Erase.
func (d *DB) Begin(ctx context.Context) (pgx.Tx, error) { return d.write.Begin(ctx) }
