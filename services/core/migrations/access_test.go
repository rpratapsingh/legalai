package migrations_test

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

type world struct {
	t                           *testing.T
	db                          *tenantdb.DB
	admin                       *pgx.Conn
	asha, bilal, boss, outsider authz.AccessScope
	client, project             uuid.UUID
}

func scope(t *testing.T, firm, user uuid.UUID) authz.AccessScope {
	pub, key, _ := ed25519.GenerateKey(nil)
	token, err := authz.Issue(key, firm, user, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := authz.Verify(pub, token)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setup: Asha owns one project for one client. Bilal is a colleague, boss is
// the firm admin, and the outsider works at another firm.
func setup(t *testing.T) *world {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := tenantdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	f1, f2 := uuid.New(), uuid.New()
	w := &world{t: t, db: db, admin: admin, asha: scope(t, f1, uuid.New()), bilal: scope(t, f1, uuid.New()),
		boss: scope(t, f1, uuid.New()), outsider: scope(t, f2, uuid.New()), client: uuid.New(), project: uuid.New()}
	w.setupSQL("INSERT INTO core.firms VALUES ($1,'Firm one'),($2,'Firm two')", f1, f2)
	for name, s := range map[string]authz.AccessScope{"asha": w.asha, "bilal": w.bilal, "boss": w.boss, "outsider": w.outsider} {
		w.setupSQL("INSERT INTO core.users (id,firm_id,email,is_admin) VALUES ($1,$2,$3,$4)", s.UserID(), s.FirmID(), name+"@example.test", name == "boss")
	}
	w.must(w.exec(w.asha, "INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Sample Client',$3)", w.client, f1, w.asha.UserID()))
	w.must(w.create(w.asha, w.project))
	return w
}

func (w *world) setupSQL(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}
func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}
func (w *world) exec(s authz.AccessScope, q string, a ...any) error {
	return w.db.Write(context.Background(), s, func(tx pgx.Tx) error { _, err := tx.Exec(context.Background(), q, a...); return err })
}
func (w *world) create(s authz.AccessScope, id uuid.UUID) error {
	return w.exec(s, "SELECT core.create_project($1,$2,'Sample project','litigation','','','')", id, w.client)
}
func (w *world) member(by, who authz.AccessScope, role any) error {
	return w.exec(by, "SELECT core.set_member($1,$2,$3)", w.project, who.UserID(), role)
}
func (w *world) count(s authz.AccessScope, table string) (n int) {
	w.t.Helper()
	w.must(w.db.Read(context.Background(), s, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT count(*) FROM core."+table).Scan(&n)
	}))
	return n
}
func (w *world) sees(s authz.AccessScope, projects, clients int, why string) {
	w.t.Helper()
	if p, c := w.count(s, "projects"), w.count(s, "clients"); p != projects || c != clients {
		w.t.Errorf("%s: sees %d projects and %d clients, want %d and %d", why, p, c, projects, clients)
	}
}

func TestProjectsArePrivateToTheirTeam(t *testing.T) {
	w := setup(t)
	w.sees(w.asha, 1, 1, "owner")
	w.sees(w.bilal, 0, 0, "colleague not on the team")
	w.sees(w.boss, 0, 0, "firm admin")
	w.sees(w.outsider, 0, 0, "another firm")
	w.must(w.member(w.asha, w.bilal, "viewer"))
	w.sees(w.bilal, 1, 1, "after being added")
	w.must(w.member(w.asha, w.bilal, nil))
	w.sees(w.bilal, 0, 0, "immediately after being removed")
}

func TestOneProjectDoesNotOpenTheClientsOthers(t *testing.T) {
	w := setup(t)
	w.must(w.create(w.asha, uuid.New()))
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.sees(w.bilal, 1, 1, "member of one of two projects")
	w.sees(w.asha, 2, 1, "owner of both")
}

func TestWallsAlwaysWin(t *testing.T) {
	w := setup(t)
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),$1,NULL,$2,NULL,'worked for the other side')", w.bilal.UserID(), w.client))
	w.sees(w.bilal, 0, 0, "walled from the client")
	w.must(w.member(w.asha, w.bilal, "owner"))
	w.sees(w.bilal, 0, 0, "added again by mistake")
	if err := w.create(w.bilal, uuid.New()); err == nil {
		t.Error("a walled person created a project for that client")
	}
	if err := w.exec(w.bilal, "SELECT core.add_wall(gen_random_uuid(),$1,NULL,$2,NULL,'x')", w.asha.UserID(), w.client); err == nil {
		t.Error("someone who is not an admin added a wall")
	}
	w.sees(w.boss, 0, 0, "adding a wall gave the admin sight of the client")
}

func TestAWallOnOneProjectLeavesTheOthersOpen(t *testing.T) {
	w := setup(t)
	second := uuid.New()
	w.must(w.create(w.asha, second))
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.must(w.exec(w.asha, "SELECT core.set_member($1,$2,'editor')", second, w.bilal.UserID()))
	w.sees(w.bilal, 2, 1, "member of both projects")
	w.must(w.exec(w.boss, "SELECT core.add_wall(gen_random_uuid(),$1,NULL,NULL,$2,'conflict on this case')", w.bilal.UserID(), w.project))
	w.sees(w.bilal, 1, 1, "walled from one project")
	var left uuid.UUID
	w.must(w.db.Read(context.Background(), w.bilal, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT id FROM core.projects").Scan(&left)
	}))
	if left != second {
		t.Error("the walled project is the one still visible")
	}
	w.sees(w.asha, 2, 1, "owner is unaffected by a colleague's wall")
}

func TestLeavingTheFirmEndsAccess(t *testing.T) {
	w := setup(t)
	w.setupSQL("UPDATE core.users SET active=false WHERE id=$1", w.asha.UserID())
	w.sees(w.asha, 0, 0, "deactivated owner")
}

func TestAccessCannotBeGrantedAroundTheRules(t *testing.T) {
	w := setup(t)
	if err := w.member(w.bilal, w.bilal, "owner"); err == nil {
		t.Error("a stranger added themselves")
	}
	w.must(w.member(w.asha, w.bilal, "editor"))
	if err := w.member(w.bilal, w.bilal, "owner"); err == nil {
		t.Error("an editor promoted themselves")
	}
	if err := w.member(w.asha, w.asha, nil); err == nil {
		t.Error("the last owner was removed")
	}
	if err := w.member(w.asha, w.outsider, "viewer"); err == nil {
		t.Error("someone from another firm was added")
	}
	f, u, p := w.bilal.FirmID(), w.bilal.UserID(), w.project
	for name, err := range map[string]error{
		"write project_access":   w.exec(w.bilal, "INSERT INTO core.project_access VALUES ($1,$2,$3,'owner')", f, u, p),
		"write members":          w.exec(w.bilal, "INSERT INTO core.project_members VALUES ($1,$2,$3,'owner')", f, p, w.boss.UserID()),
		"become admin":           w.exec(w.bilal, "UPDATE core.users SET is_admin=true"),
		"read walls":             w.exec(w.bilal, "SELECT * FROM core.ethical_walls"),
		"recompute another user": w.exec(w.bilal, "SELECT core.refresh_access($1,$2)", f, u),
		"edit the audit log":     w.exec(w.asha, "UPDATE core.audit_events SET action='x'"),
		"delete the audit log":   w.exec(w.asha, "DELETE FROM core.audit_events"),
		"audit as someone else":  w.exec(w.asha, "INSERT INTO core.audit_events (firm_id,user_id,action) VALUES ($1,$2,'x')", f, u),
		"turn off the row rules": w.exec(w.asha, "ALTER TABLE core.projects DISABLE ROW LEVEL SECURITY"),
		"add a client elsewhere": w.exec(w.asha, "INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'x',$3)", uuid.New(), w.outsider.FirmID(), w.outsider.UserID()),
	} {
		if err == nil {
			t.Errorf("%s was allowed", name)
		}
	}
}

func TestNoIdentityMeansNoData(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	if err := w.db.Read(ctx, authz.AccessScope{}, func(pgx.Tx) error { return nil }); err == nil {
		t.Error("a call without a scope was allowed")
	}
	// Straight to the database, after another request used the same connection.
	cfg := w.admin.Config().Copy()
	cfg.User, cfg.Password = "app_core", "local-only"
	c, err := pgx.ConnectConfig(ctx, cfg)
	w.must(err)
	defer c.Close(ctx)
	query := func() error { var n int; return c.QueryRow(ctx, "SELECT count(*) FROM core.projects").Scan(&n) }
	if query() == nil {
		t.Error("query with no identity returned a result")
	}
	tx, _ := c.Begin(ctx)
	_, err = tx.Exec(ctx, "SELECT set_config('app.firm_id',$1,true), set_config('app.user_id',$2,true)", w.asha.FirmID().String(), w.asha.UserID().String())
	w.must(err)
	w.must(tx.Commit(ctx))
	if query() == nil {
		t.Error("the previous request's identity leaked into this one")
	}
}

func TestReadsCannotWrite(t *testing.T) {
	w := setup(t)
	err := w.db.Read(context.Background(), w.asha, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), "INSERT INTO core.audit_events (firm_id,user_id,action) VALUES ($1,$2,'x')", w.asha.FirmID(), w.asha.UserID())
		return err
	})
	if err == nil {
		t.Error("a read transaction wrote data")
	}
}

func TestReviewersStayOutOfMatters(t *testing.T) {
	ctx := context.Background()
	w := setup(t)
	try := func(q string, a ...any) error { _, err := w.admin.Exec(ctx, q, a...); return err }
	if err := try("UPDATE core.users SET is_reviewer=true WHERE id=$1", w.asha.UserID()); err == nil {
		t.Error("someone in a matter became a reviewer")
	}
	if err := try("UPDATE core.users SET is_reviewer=true WHERE id=$1", w.boss.UserID()); err == nil {
		t.Error("a firm's admin became a reviewer")
	}
	if err := try("UPDATE core.users SET is_reviewer=true WHERE id=$1", w.bilal.UserID()); err != nil {
		t.Fatal(err)
	}
	if err := try("INSERT INTO core.project_members VALUES ($1,$2,$3,'viewer')", w.bilal.FirmID(), w.project, w.bilal.UserID()); err == nil {
		t.Error("a reviewer joined a matter")
	}
	for who, want := range map[uuid.UUID]bool{w.bilal.UserID(): true, w.asha.UserID(): false} {
		hash := []byte(who.String())
		if err := try("INSERT INTO core.sessions (token_hash,firm_id,user_id) VALUES ($1,$2,$3)", hash, w.asha.FirmID(), who); err != nil {
			t.Fatal(err)
		}
		var person uuid.UUID
		var reviewer bool
		if err := w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT person, reviewer FROM core.session_identity($1)`, hash).Scan(&person, &reviewer)
		}); err != nil || person != who || reviewer != want {
			t.Errorf("the session says %v reviewer %v, %v", person, reviewer, err)
		}
	}
}
