package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"legalai.local/legalai/services/agents/migrations"
)

// back takes the schema to the version before the one named, as in production, and up again.
func back(t *testing.T, admin string, before int64, check func()) {
	t.Helper()
	db, err := sql.Open("pgx", admin+"&role=migrator")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithTableName("agents.migrations"))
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

func TestDocumentsCanBeTakenBack(t *testing.T) {
	w := setup(t)
	back(t, w.db.Config().ConnString(), 20270208090000-1, func() {
		if n := w.number("SELECT count(*) FROM pg_tables WHERE schemaname='agents' AND tablename LIKE 'written%'"); n != 0 {
			t.Errorf("%d tables are left", n)
		}
	})
	if n := w.number("SELECT count(*) FROM agents.written_documents"); n != 0 {
		t.Errorf("%d documents", n)
	}
}
