// Command firm measures the database with an invented firm the size of a large one.
// Everything happens in its own database, legalai_load, on this computer only, so
// the firms of `make dev` are never touched.
//
//	make load-firm                          once: make the database and the firm
//	LOAD_DB=legalai_load make dev           in one window: the app, on that database
//	make load MIX=reading                   in another: reading, working or admin
//	make load-report                        what took the database's time
//	make load-firm-drop CONFIRM=yes         remove the database again
package main

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	agents "legalai.local/legalai/services/agents/migrations"
	core "legalai.local/legalai/services/core/migrations"
	corpus "legalai.local/legalai/services/corpus/migrations"
	modelgw "legalai.local/legalai/services/modelgw/migrations"
	research "legalai.local/legalai/services/research/migrations"
	search "legalai.local/legalai/services/search/migrations"
)

// Name is the only database this command works on.
const Name = "legalai_load"

//go:embed seed.sql
var seed string

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "say seed, check, run, report or drop")
		os.Exit(2)
	}
	ctx := context.Background()
	run := map[string]func(context.Context) error{"seed": seedFirm, "check": checkFirm, "drop": drop, "run": mix, "report": report}[os.Args[1]]
	if run == nil {
		fmt.Fprintln(os.Stderr, "say seed, check, run, report or drop")
		os.Exit(2)
	}
	if err := run(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "load:", err)
		os.Exit(1)
	}
}

// address is the local Postgres as its superuser, from compose.yaml. Nothing else
// is accepted.
func address(database string) (string, error) {
	raw := os.Getenv("LOAD_ADMIN_URL")
	if raw == "" {
		raw = "postgres://postgres:local-only@127.0.0.1:5432/postgres?sslmode=disable"
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() != "127.0.0.1" && u.Hostname() != "localhost" {
		return "", errors.New("only the Postgres on this computer")
	}
	u.Path = "/" + database
	return u.String(), nil
}

func connect(ctx context.Context, database string) (*pgx.Conn, error) {
	at, err := address(database)
	if err != nil {
		return nil, err
	}
	return pgx.Connect(ctx, at)
}

// loadDB opens legalai_load and refuses to go on if it is any other database.
func loadDB(ctx context.Context) (*pgx.Conn, error) {
	c, err := connect(ctx, Name)
	if err != nil {
		return nil, fmt.Errorf("no %s here yet; make load-firm makes it: %w", Name, err)
	}
	var name string
	if err := c.QueryRow(ctx, `SELECT current_database()`).Scan(&name); err != nil || name != Name {
		c.Close(ctx)
		return nil, fmt.Errorf("this is %q, not %s", name, Name)
	}
	return c, nil
}

func seedFirm(ctx context.Context) error {
	admin, err := connect(ctx, "postgres")
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	var there bool
	if err := admin.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, Name).Scan(&there); err != nil {
		return err
	}
	if there {
		return fmt.Errorf("%s is there already; make load-firm-drop CONFIRM=yes removes it", Name)
	}
	if _, err := admin.Exec(ctx, `CREATE DATABASE `+Name); err != nil {
		return err
	}
	db, err := loadDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	// The same schemas and grants as infra/local/postgres/01-roles.sql. The roles
	// belong to the whole server and are there already.
	if _, err := db.Exec(ctx, `
		GRANT CREATE ON DATABASE `+Name+` TO migrator;
		DO $$ DECLARE s text; BEGIN
		  FOREACH s IN ARRAY ARRAY['core','research','agents','ingest','search','modelgw','corpus','control'] LOOP
		    EXECUTE format('CREATE SCHEMA %I AUTHORIZATION migrator', s);
		    EXECUTE format('GRANT USAGE ON SCHEMA %I TO %I', s, 'app_'||s);
		  END LOOP;
		END $$;
		REVOKE CREATE ON SCHEMA public FROM PUBLIC;
		CREATE EXTENSION IF NOT EXISTS pg_stat_statements;`); err != nil {
		return err
	}
	if err := migrate(ctx); err != nil {
		return err
	}
	began := time.Now()
	if _, err := db.Exec(ctx, seed); err != nil {
		return fmt.Errorf("filling the firm: %w", err)
	}
	fmt.Printf("the firm went in in %s\n", time.Since(began).Round(time.Second))
	// Access for everyone at once, the way it is rebuilt after a big change.
	began = time.Now()
	if _, err := db.Exec(ctx, `SELECT count(core.refresh_access(firm_id, id)) FROM core.people WHERE firm_id = md5('firm1')::uuid`); err != nil {
		return fmt.Errorf("building access: %w", err)
	}
	fmt.Printf("access for 2,000 people was built in %s\n", time.Since(began).Round(time.Millisecond))
	if _, err := db.Exec(ctx, `ANALYZE`); err != nil {
		return err
	}
	return check(ctx, db)
}

// migrate runs every service's migrations, in the order make dev does.
func migrate(ctx context.Context) error {
	at, err := address(Name)
	if err != nil {
		return err
	}
	u, _ := url.Parse(at)
	u.User = url.UserPassword("migrator", "local-only")
	db, err := sql.Open("pgx", u.String())
	if err != nil {
		return err
	}
	defer db.Close()
	for _, s := range []struct {
		name string
		fs   fs.FS
	}{{"core", core.FS}, {"corpus", corpus.FS}, {"research", research.FS}, {"search", search.FS}, {"agents", agents.FS}, {"modelgw", modelgw.FS}} {
		p, err := goose.NewProvider(goose.DialectPostgres, db, s.fs, goose.WithTableName(s.name+".migrations"), goose.WithAllowOutofOrder(true))
		if err != nil {
			return err
		}
		if _, err := p.Up(ctx); err != nil {
			return fmt.Errorf("%s migrations: %w", s.name, err)
		}
	}
	return nil
}

func checkFirm(ctx context.Context) error {
	db, err := loadDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close(ctx)
	return check(ctx, db)
}

// check compares the firm with what was planned, and access with a plain count
// made without core.refresh_access.
func check(ctx context.Context, db *pgx.Conn) error {
	var counts [8]int64
	if err := db.QueryRow(ctx, `SELECT (SELECT count(*) FROM core.people), (SELECT count(*) FROM core.groups), (SELECT count(*) FROM core.matters),
		(SELECT count(*) FROM core.files), (SELECT count(*) FROM core.activity), (SELECT count(*) FROM core.matter_access),
		(SELECT count(*) FROM core.matters m WHERE NOT EXISTS (SELECT 1 FROM core.matter_access a WHERE a.matter_id = m.id AND a.role = 'owner')),
		(SELECT count(*) FROM core.matter_access a JOIN core.people p ON p.id = a.person_id WHERE p.is_admin)`).Scan(
		&counts[0], &counts[1], &counts[2], &counts[3], &counts[4], &counts[5], &counts[6], &counts[7]); err != nil {
		return err
	}
	fmt.Printf("people %d, groups %d, matters %d, files %d, activity %d, access rows %d\n", counts[0], counts[1], counts[2], counts[3], counts[4], counts[5])
	var plain int64
	if err := db.QueryRow(ctx, `
		WITH given AS (
		  SELECT matter_id, person_id FROM core.matter_members
		  UNION SELECT mg.matter_id, gm.person_id FROM core.matter_groups mg JOIN core.group_members gm USING (firm_id, group_id)),
		walled AS (
		  SELECT g.matter_id, g.person_id FROM given g JOIN core.matters m ON m.id = g.matter_id JOIN core.ethical_walls w ON w.lifted_at IS NULL
		    AND (w.matter_id = m.id OR w.client_id = m.client_id)
		    AND (w.person_id = g.person_id OR w.group_id IN (SELECT group_id FROM core.group_members x WHERE x.person_id = g.person_id)))
		SELECT count(*) FROM (SELECT * FROM given EXCEPT SELECT * FROM walled) x`).Scan(&plain); err != nil {
		return err
	}
	switch {
	case counts[6] > 0:
		return fmt.Errorf("%d matters have no owner who can open them", counts[6])
	case counts[7] > 0:
		return errors.New("an admin can open a matter")
	case plain != counts[5]:
		return fmt.Errorf("access has %d rows, but members, groups and walls give %d", counts[5], plain)
	}
	fmt.Println("checked: every matter has an owner, no admin opens a matter, and access matches members, groups and walls")
	return nil
}

func drop(ctx context.Context) error {
	if os.Getenv("CONFIRM") != "yes" {
		return fmt.Errorf("this deletes %s and everything in it; say CONFIRM=yes", Name)
	}
	admin, err := connect(ctx, "postgres")
	if err != nil {
		return err
	}
	defer admin.Close(ctx)
	_, err = admin.Exec(ctx, `DROP DATABASE IF EXISTS `+Name+` WITH (FORCE)`)
	return err
}
