package migrations_test

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/control"
	"legalai.local/legalai/services/core/internal/matters"
	"legalai.local/legalai/services/core/migrations"
)

type world struct {
	t                           *testing.T
	db                          *firmdb.DB
	admin                       *pgx.Conn
	asha, bilal, boss, outsider authz.AccessScope
	client, matter              uuid.UUID
}

func scope(t *testing.T, firm, person uuid.UUID) authz.AccessScope {
	pub, key, _ := ed25519.GenerateKey(nil)
	token, err := authz.Issue(key, firm, person, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s, err := authz.Verify(pub, token)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// setup: Asha owns one matter for one client. Bilal is a colleague, boss is
// the firm admin, and the outsider works at another firm.
func setup(t *testing.T) *world {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, appURL, "")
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
		boss: scope(t, f1, uuid.New()), outsider: scope(t, f2, uuid.New()), client: uuid.New(), matter: uuid.New()}
	w.setupSQL("INSERT INTO core.firms VALUES ($1,'Firm one'),($2,'Firm two')", f1, f2)
	for name, s := range map[string]authz.AccessScope{"asha": w.asha, "bilal": w.bilal, "boss": w.boss, "outsider": w.outsider} {
		w.setupSQL("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,$3,$4)", s.PersonID(), s.FirmID(), name+"@example.test", name == "boss")
	}
	w.must(w.exec(w.asha, "INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'Sample Client',$3)", w.client, f1, w.asha.PersonID()))
	w.must(w.create(w.asha, w.matter))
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
	return w.newMatter(s, id, w.client, "Sample matter", "litigation")
}

// newMatter and setMember go through the same Go code as the API.
func (w *world) newMatter(s authz.AccessScope, id, client uuid.UUID, name, kind string) error {
	return w.db.Write(context.Background(), s, func(tx pgx.Tx) error {
		_, err := matters.Create(context.Background(), tx, matters.Matter{ID: id, Client: client, Name: name, Kind: kind})
		return err
	})
}
func (w *world) setMember(by authz.AccessScope, matter, person uuid.UUID, role any) error {
	var r *string
	if s, ok := role.(string); ok {
		r = &s
	}
	return w.db.Write(context.Background(), by, func(tx pgx.Tx) error { return matters.SetMember(context.Background(), tx, matter, person, r) })
}

// wall puts up a wall as the admin s, through the Go code the app uses.
func (w *world) wall(s authz.AccessScope, person, group, client, matter any, reason string) error {
	id := func(v any) *uuid.UUID {
		switch x := v.(type) {
		case uuid.UUID:
			return &x
		case *uuid.UUID:
			return x
		}
		return nil
	}
	return w.db.Write(context.Background(), s, func(tx pgx.Tx) error {
		return control.AddWall(context.Background(), tx, control.NewWall{ID: uuid.New(), Person: id(person), Group: id(group), Client: id(client), Matter: id(matter), Reason: reason})
	})
}

func (w *world) member(by, who authz.AccessScope, role any) error {
	return w.setMember(by, w.matter, who.PersonID(), role)
}
func (w *world) count(s authz.AccessScope, table string) (n int) {
	w.t.Helper()
	w.must(w.db.Read(context.Background(), s, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT count(*) FROM core."+table).Scan(&n)
	}))
	return n
}
func (w *world) sees(s authz.AccessScope, matters, clients int, why string) {
	w.t.Helper()
	if p, c := w.count(s, "matters"), w.count(s, "clients"); p != matters || c != clients {
		w.t.Errorf("%s: sees %d matters and %d clients, want %d and %d", why, p, c, matters, clients)
	}
}

func TestMattersArePrivateToTheirTeam(t *testing.T) {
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

func TestOneMatterDoesNotOpenTheClientsOthers(t *testing.T) {
	w := setup(t)
	w.must(w.create(w.asha, uuid.New()))
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.sees(w.bilal, 1, 1, "member of one of two matters")
	w.sees(w.asha, 2, 1, "owner of both")
}

func TestWallsAlwaysWin(t *testing.T) {
	w := setup(t)
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.must(w.wall(w.boss, w.bilal.PersonID(), nil, w.client, nil, "worked for the other side"))
	w.sees(w.bilal, 0, 0, "walled from the client")
	w.must(w.member(w.asha, w.bilal, "owner"))
	w.sees(w.bilal, 0, 0, "added again by mistake")
	if err := w.create(w.bilal, uuid.New()); err == nil {
		t.Error("a walled person created a matter for that client")
	}
	if err := w.wall(w.bilal, w.asha.PersonID(), nil, w.client, nil, "x"); err == nil {
		t.Error("someone who is not an admin added a wall")
	}
	w.sees(w.boss, 0, 0, "adding a wall gave the admin sight of the client")
}

func TestAWallOnOneMatterLeavesTheOthersOpen(t *testing.T) {
	w := setup(t)
	second := uuid.New()
	w.must(w.create(w.asha, second))
	w.must(w.member(w.asha, w.bilal, "editor"))
	w.must(w.setMember(w.asha, second, w.bilal.PersonID(), "editor"))
	w.sees(w.bilal, 2, 1, "member of both matters")
	w.must(w.wall(w.boss, w.bilal.PersonID(), nil, nil, w.matter, "conflict on this case"))
	w.sees(w.bilal, 1, 1, "walled from one matter")
	var left uuid.UUID
	w.must(w.db.Read(context.Background(), w.bilal, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT id FROM core.matters").Scan(&left)
	}))
	if left != second {
		t.Error("the walled matter is the one still visible")
	}
	w.sees(w.asha, 2, 1, "owner is unaffected by a colleague's wall")
}

func TestLeavingTheFirmEndsAccess(t *testing.T) {
	w := setup(t)
	w.setupSQL("UPDATE core.people SET active=false WHERE id=$1", w.asha.PersonID())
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
	f, u, p := w.bilal.FirmID(), w.bilal.PersonID(), w.matter
	for name, err := range map[string]error{
		"write matter_access":      w.exec(w.bilal, "INSERT INTO core.matter_access VALUES ($1,$2,$3,'owner')", f, u, p),
		"write members":            w.exec(w.bilal, "INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", f, p, w.boss.PersonID()),
		"recompute another person": w.exec(w.bilal, "SELECT core.refresh_access($1,$2)", f, u),
		"edit the audit log":       w.exec(w.asha, "UPDATE core.activity SET action='x'"),
		"delete the audit log":     w.exec(w.asha, "DELETE FROM core.activity"),
		"audit as someone else":    w.exec(w.asha, "INSERT INTO core.activity (firm_id,person_id,action) VALUES ($1,$2,'x')", f, u),
		"turn off the row rules":   w.exec(w.asha, "ALTER TABLE core.matters DISABLE ROW LEVEL SECURITY"),
		"add a client elsewhere":   w.exec(w.asha, "INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'x',$3)", uuid.New(), w.outsider.FirmID(), w.outsider.PersonID()),
	} {
		if err == nil {
			t.Errorf("%s was allowed", name)
		}
	}
	// Core reads walls now, for admins: a lawyer sees none.
	if n := w.count(w.bilal, "ethical_walls"); n != 0 {
		t.Errorf("a lawyer sees %d walls", n)
	}
	// Core may change people now, for admins: for anyone else nothing changes.
	if n := w.changed(w.bilal, "UPDATE core.people SET is_admin=true"); n != 0 {
		t.Errorf("a lawyer made %d people admins", n)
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
	query := func() error { var n int; return c.QueryRow(ctx, "SELECT count(*) FROM core.matters").Scan(&n) }
	if query() == nil {
		t.Error("query with no identity returned a result")
	}
	tx, _ := c.Begin(ctx)
	_, err = tx.Exec(ctx, "SELECT set_config('app.firm_id',$1,true), set_config('app.person_id',$2,true)", w.asha.FirmID().String(), w.asha.PersonID().String())
	w.must(err)
	w.must(tx.Commit(ctx))
	if query() == nil {
		t.Error("the previous request's identity leaked into this one")
	}
}

func TestReadsCannotWrite(t *testing.T) {
	w := setup(t)
	err := w.db.Read(context.Background(), w.asha, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), "INSERT INTO core.activity (firm_id,person_id,action) VALUES ($1,$2,'x')", w.asha.FirmID(), w.asha.PersonID())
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
	if err := try("UPDATE core.people SET is_reviewer=true WHERE id=$1", w.asha.PersonID()); err == nil {
		t.Error("someone in a matter became a reviewer")
	}
	if err := try("UPDATE core.people SET is_reviewer=true WHERE id=$1", w.boss.PersonID()); err == nil {
		t.Error("a firm's admin became a reviewer")
	}
	if err := try("UPDATE core.people SET is_reviewer=true WHERE id=$1", w.bilal.PersonID()); err != nil {
		t.Fatal(err)
	}
	if err := try("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", w.bilal.FirmID(), w.matter, w.bilal.PersonID()); err == nil {
		t.Error("a reviewer joined a matter")
	}
	for who, want := range map[uuid.UUID]bool{w.bilal.PersonID(): true, w.asha.PersonID(): false} {
		hash := []byte(who.String())
		if err := try("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ($1,$2,$3)", hash, w.asha.FirmID(), who); err != nil {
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
