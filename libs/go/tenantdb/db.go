// Package tenantdb is the only way into Postgres for application code. Each call
// runs in a transaction that tells the row rules which firm and person is asking.
package tenantdb

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"legalai.local/legalai/libs/go/authz"
)

type DB struct{ write, read *pgxpool.Pool }

// Open connects to the writer and the reader. They may be the same address;
// splitting them later is a configuration change.
func Open(ctx context.Context, writeURL, readURL string) (*DB, error) {
	w, err := pgxpool.New(ctx, writeURL)
	if err != nil {
		return nil, fmt.Errorf("tenantdb: writer: %w", err)
	}
	if readURL == "" || readURL == writeURL {
		return &DB{w, w}, nil
	}
	r, err := pgxpool.New(ctx, readURL)
	if err != nil {
		w.Close()
		return nil, fmt.Errorf("tenantdb: reader: %w", err)
	}
	return &DB{w, r}, nil
}

func (d *DB) Close() {
	d.write.Close()
	if d.read != d.write {
		d.read.Close()
	}
}

// Write uses the writer. Use it for changes, for permission decisions, and for
// any read that must see a change made moments ago.
func (d *DB) Write(ctx context.Context, s authz.AccessScope, fn func(pgx.Tx) error) error {
	return run(ctx, d.write, s, pgx.TxOptions{}, fn)
}

// Read may use a reader that lags slightly. The transaction cannot write.
func (d *DB) Read(ctx context.Context, s authz.AccessScope, fn func(pgx.Tx) error) error {
	return run(ctx, d.read, s, pgx.TxOptions{AccessMode: pgx.ReadOnly}, fn)
}

// BeforeSignIn runs without an identity, for looking up a session. The row rules
// refuse every table in this state, so only functions made for sign-in work.
func (d *DB) BeforeSignIn(ctx context.Context, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.write, fn)
}

func run(ctx context.Context, p *pgxpool.Pool, s authz.AccessScope, o pgx.TxOptions, fn func(pgx.Tx) error) error {
	if !s.Valid() {
		return errors.New("tenantdb: no access scope")
	}
	return pgx.BeginTxFunc(ctx, p, o, func(tx pgx.Tx) error {
		// true = only for this transaction, so it cannot reach the next request.
		if _, err := tx.Exec(ctx, `SELECT set_config('app.firm_id',$1,true), set_config('app.person_id',$2,true)`,
			s.FirmID().String(), s.PersonID().String()); err != nil {
			return fmt.Errorf("tenantdb: set scope: %w", err)
		}
		return fn(tx)
	})
}
