package migrations_test

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// Business steps now run in Go, so core's role may write some tables itself.
// These are the rules the database still holds for them, whatever the Go code does.

func (w *world) changed(s authz.AccessScope, q string, a ...any) (n int64) {
	w.t.Helper()
	w.must(w.db.Write(context.Background(), s, func(tx pgx.Tx) error {
		done, err := tx.Exec(context.Background(), q, a...)
		n = done.RowsAffected()
		return err
	}))
	return n
}

func TestOnlyAnAdminReadsUsageOrChangesTheLimit(t *testing.T) {
	w := setup(t)
	for _, s := range []authz.AccessScope{w.asha, w.boss, w.outsider} {
		w.setupSQL(`INSERT INTO core.usage (day,firm_id,matter_id,person_id,job,model,calls,input_tokens,output_tokens,cached_tokens)
			VALUES (current_date,$1,$2,$3,'drafting','m',1,10,0,0)`, s.FirmID(), w.matter, s.PersonID())
	}
	if n := w.count(w.asha, "usage"); n != 0 {
		t.Errorf("a lawyer reads %d usage rows", n)
	}
	if n := w.count(w.boss, "usage"); n != 2 {
		t.Errorf("the admin reads %d usage rows, want their own firm's 2", n)
	}
	if n := w.changed(w.asha, "UPDATE core.firms SET monthly_tokens = 5"); n != 0 {
		t.Error("a lawyer changed the limit")
	}
	if n := w.changed(w.boss, "UPDATE core.firms SET monthly_tokens = 5"); n != 1 {
		t.Errorf("the admin changed %d firms, want their own", n)
	}
	// The admin may change the limit and nothing else of the firm.
	for _, q := range []string{"UPDATE core.firms SET name = 'x'", "UPDATE core.firms SET password_login = false", "UPDATE core.firms SET trash_days = 1"} {
		if err := w.exec(w.boss, q); err == nil {
			t.Errorf("the admin may %s", q)
		}
	}
}

func TestAdminMattersNamesOnlyWhatTheAdminMaySee(t *testing.T) {
	w := setup(t)
	names := func(s authz.AccessScope) (named, restricted int) {
		t.Helper()
		w.must(w.db.Read(context.Background(), s, func(tx pgx.Tx) error {
			return tx.QueryRow(context.Background(), `SELECT count(name), count(*) FILTER (WHERE restricted) FROM core.admin_matters`).Scan(&named, &restricted)
		}))
		return named, restricted
	}
	if n, _ := names(w.asha); n != 0 {
		t.Errorf("a lawyer finds %d matters in the admin list", n)
	}
	if n, _ := names(w.outsider); n != 0 {
		t.Errorf("another firm finds %d", n)
	}
	if n, r := names(w.boss); n != 1 || r != 0 {
		t.Errorf("the admin: %d named, %d restricted", n, r)
	}
	w.setupSQL("INSERT INTO core.ethical_walls (firm_id,person_id,client_id,reason,created_by) VALUES ($1,$2,$3,'a test',$2)", w.boss.FirmID(), w.boss.PersonID(), w.client)
	if n, r := names(w.boss); n != 0 || r != 1 {
		t.Errorf("behind a wall the admin: %d named, %d restricted", n, r)
	}
	var content int
	w.must(w.db.Read(context.Background(), w.boss, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), `SELECT count(*) FROM information_schema.columns WHERE table_schema='core' AND table_name='admin_matters'
			AND column_name NOT IN ('firm_id','id','client_id','restricted','name','client','has_owner','in_trash')`).Scan(&content)
	}))
	if content != 0 {
		t.Errorf("the admin list has %d more columns than names", content)
	}
}
