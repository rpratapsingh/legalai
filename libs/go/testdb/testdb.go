// Package testdb gives each test its own real Postgres database, created with
// the same roles as production, and removes it afterwards.
package testdb

import (
	"context"
	"database/sql"
	"io/fs"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Set is one service's migrations. List services in the order they depend on.
type Set struct {
	Schema string
	Files  fs.FS
}

// New migrates one service's database. See NewWith.
func New(t *testing.T, role string, migrations fs.FS) (admin, app string) {
	t.Helper()
	return NewWith(t, role, Set{strings.TrimPrefix(role, "app_"), migrations})
}

// NewWith migrates a fresh database and returns connection strings for the
// superuser (test setup only) and for the given application role.
func NewWith(t *testing.T, role string, sets ...Set) (admin, app string) {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		base = "postgres://postgres:local-only@127.0.0.1:5432/postgres?sslmode=disable"
	}
	ctx, name := context.Background(), "t_"+strings.ReplaceAll(uuid.NewString(), "-", "")
	root, err := pgx.Connect(ctx, base)
	if err != nil {
		// Never skip: a skipped isolation test looks the same as a passing one.
		t.Fatalf("Postgres is not reachable; run `make up`: %v", err)
	}
	if _, err := root.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = root.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		_ = root.Close(ctx)
	})
	admin = withUser(t, base, "", name)
	a, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	setup := []string{"GRANT CREATE ON DATABASE " + name + " TO migrator"}
	for _, s := range sets {
		setup = append(setup, "CREATE SCHEMA "+s.Schema+" AUTHORIZATION migrator", "GRANT USAGE ON SCHEMA "+s.Schema+" TO app_"+s.Schema)
	}
	for _, q := range setup {
		if _, err := a.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	m, err := sql.Open("pgx", withUser(t, base, "migrator", name))
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	for _, s := range sets {
		p, err := goose.NewProvider(goose.DialectPostgres, m, s.Files, goose.WithTableName(s.Schema+".migrations"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
	}
	return admin, withUser(t, base, role, name)
}

func withUser(t *testing.T, base, login, db string) string {
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	if login != "" {
		u.User = url.UserPassword(login, "local-only")
	}
	u.Path = "/" + db
	return u.String()
}
