package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"legalai.local/legalai/services/modelgw/migrations"
)

// back takes the schema to the version before the one named, as in production, and up again.
func back(t *testing.T, admin string, before int64, check func()) {
	t.Helper()
	db, err := sql.Open("pgx", admin+"&role=migrator")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("modelgw.migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(context.Background(), before); err != nil {
		t.Fatal(err)
	}
	check()
	if _, err := provider.Up(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The rule before this one shows a matter's calls to its owner, so the words of
// somebody's own document must not be there any more when it comes back.
func TestTakingBackThePrivateCallsShowsNobodyTheirWords(t *testing.T) {
	w := setup(t)
	w.record(w.matter, "p1", "An answer.")
	private := w.record(w.matter, "p1", "Dear Sir.")
	w.sql("UPDATE modelgw.model_calls SET work='task:'||gen_random_uuid()||'/written' WHERE id=$1", private)
	back(t, w.admin.Config().ConnString(), 20270208090000-1, func() {
		if n := w.number("SELECT count(*) FROM modelgw.model_calls"); n != 1 || w.number("SELECT count(*) FROM modelgw.model_calls WHERE id=$1", private) != 0 {
			t.Errorf("%d calls are left, or the private one is", n)
		}
		if n := w.number("SELECT count(*) FROM modelgw.model_call_sources WHERE call_id=$1", private); n != 0 {
			t.Errorf("%d of its sources are left", n)
		}
	})
}

// The rules before this one show a call to people who can open only one of its two matters.
func TestTakingBackTwoMattersShowsNobodyTheOther(t *testing.T) {
	w := setup(t)
	w.record(w.matter, "p1", "Of one matter.")
	both := w.record(w.matter, "p1", "Of two matters.")
	w.sql("UPDATE modelgw.model_calls SET second_matter_id=$2 WHERE id=$1", both, w.elsewhere)
	back(t, w.admin.Config().ConnString(), 20270211090000-1, func() {
		if n := w.number("SELECT count(*) FROM modelgw.model_calls"); n != 1 || w.number("SELECT count(*) FROM modelgw.model_calls WHERE id=$1", both) != 0 {
			t.Errorf("%d calls are left, or the one of two matters is", n)
		}
	})
}
