package migrations_test

import (
	"context"
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

// The schema can be taken down to nothing and built again, and access works
// once it is back.
func TestSchemaGoesDownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	admin, _ := testdb.New(t, "app_core", migrations.FS)
	db, err := sql.Open("pgx", admin)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	run := func(q string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	releases, err := sql.Open("pgx", admin+"&role=migrator") // as in production, so tables get the right owner
	if err != nil {
		t.Fatal(err)
	}
	defer releases.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, releases, migrations.FS, goose.WithTableName("core.migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 0); err != nil {
		t.Fatal(err)
	}
	var left int
	err = db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'core' AND c.relkind IN ('r','p','v') AND c.relname <> 'migrations')
		+ (SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace WHERE n.nspname = 'core')`).Scan(&left)
	if err != nil || left != 0 {
		t.Fatalf("after going down, %d tables, views and functions are left, %v", left, err)
	}
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	const f, a, b, c, p = "'00000000-0000-4000-8000-00000000000f'", "'00000000-0000-4000-8000-00000000000a'", "'00000000-0000-4000-8000-00000000000b'", "'00000000-0000-4000-8000-00000000000c'", "'00000000-0000-4000-8000-00000000000d'"
	run("INSERT INTO core.firms VALUES (" + f + ",'F')")
	run("INSERT INTO core.people (id,firm_id,email) VALUES (" + a + "," + f + ",'a@f.test'),(" + b + "," + f + ",'b@f.test')")
	run("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES (" + c + "," + f + ",'C'," + a + ")")
	run("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES (" + p + "," + f + "," + c + ",'P','contract')")
	run("INSERT INTO core.matter_members VALUES (" + f + "," + p + "," + a + ",'owner'),(" + f + "," + p + "," + b + ",'viewer')")
	run("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES (" + f + "," + b + "," + p + ",'x'," + a + ")")
	var n int
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM core.matter_access").Scan(&n); err != nil || n != 1 {
		t.Errorf("%d people can open the walled matter, want 1, %v", n, err)
	}
}
