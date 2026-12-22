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

// A release can be taken back: what people and walls added goes away and comes
// again, and who may open what stays right on the way.
func TestPeopleAndWallsCanBeRolledBack(t *testing.T) {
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
	access := func(want int, when string) {
		t.Helper()
		var n int
		if err := db.QueryRowContext(ctx, "SELECT count(*) FROM core.matter_access").Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d people can open the matter, want %d, %v", when, n, want, err)
		}
	}
	const f, a, b, c, p, g = "'00000000-0000-4000-8000-00000000000f'", "'00000000-0000-4000-8000-00000000000a'", "'00000000-0000-4000-8000-00000000000b'", "'00000000-0000-4000-8000-00000000000c'", "'00000000-0000-4000-8000-00000000000d'", "'00000000-0000-4000-8000-00000000000e'"
	run("INSERT INTO core.firms VALUES (" + f + ",'F')")
	run("INSERT INTO core.people (id,firm_id,email) VALUES (" + a + "," + f + ",'a@f.test'),(" + b + "," + f + ",'b@f.test')")
	run("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES (" + c + "," + f + ",'C'," + a + ")")
	run("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES (" + p + "," + f + "," + c + ",'P','contract')")
	run("INSERT INTO core.matter_members VALUES (" + f + "," + p + "," + a + ",'owner'),(" + f + "," + p + "," + b + ",'viewer')")
	run("INSERT INTO core.groups (id,firm_id,name) VALUES (" + g + "," + f + ",'G')")
	run("INSERT INTO core.group_members VALUES (" + f + "," + g + "," + a + ")")
	run("INSERT INTO core.ethical_walls (firm_id,person_id,client_id,reason,created_by) VALUES (" + f + "," + b + "," + c + ",'x'," + a + ")")
	access(1, "with a wall")
	releases, err := sql.Open("pgx", admin+"&role=migrator") // as in production, so new tables get the right owner
	if err != nil {
		t.Fatal(err)
	}
	defer releases.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, releases, migrations.FS, goose.WithTableName("core.migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.DownTo(ctx, 20261223090000); err != nil {
		t.Fatal(err)
	}
	access(1, "after going back, with the wall still up")
	run("DELETE FROM core.ethical_walls")
	access(2, "after the old version lifts the wall")
	if _, err := provider.Up(ctx); err != nil {
		t.Fatal(err)
	}
	run("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES (" + f + "," + b + "," + p + ",'x'," + a + ")")
	access(1, "forward again")
}
