package migrations_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/migrations"
)

// The agents log a lawyer's decision through core's API, inside their own
// transaction, and core writes it with activity.Decision. Only the matter's owners
// and editors, only known kinds, IDs only.
func TestADecisionIsLoggedByIDOnly(t *testing.T) {
	ctx := context.Background()
	admin, app := testdb.NewWith(t, "app_core", testdb.Set{Schema: "core", Files: migrations.FS})
	a, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close(ctx)
	core, err := pgx.Connect(ctx, app)
	if err != nil {
		t.Fatal(err)
	}
	defer core.Close(ctx)
	firm, other, owner, viewer, stranger, client, matter := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{
		{"INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", []any{firm, other}},
		{"INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@f.test'),($2,$4,'v@f.test'),($3,$5,'s@g.test')", []any{owner, viewer, stranger, firm, other}},
		{"INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", []any{client, firm, owner}},
		{"INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", []any{matter, firm, client}},
		{"INSERT INTO core.matter_access (firm_id,person_id,matter_id,role) VALUES ($1,$2,$4,'owner'),($1,$3,$4,'viewer')", []any{firm, owner, viewer, matter}},
	} {
		if _, err := a.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	decide := func(f, who uuid.UUID, on, how string) error {
		return pgx.BeginFunc(ctx, core, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `SELECT set_config('app.firm_id',$1,true), set_config('app.person_id',$2,true)`, f.String(), who.String()); err != nil {
				return err
			}
			in := uuid.New()
			return activity.Decision(ctx, tx, matter, on, uuid.New(), how, &in)
		})
	}
	if err := decide(firm, owner, "edit", "accepted"); err != nil {
		t.Fatalf("the owner's decision was refused: %v", err)
	}
	for name, err := range map[string]error{
		"a viewer":         decide(firm, viewer, "cell", "confirmed"),
		"another firm":     decide(other, stranger, "cell", "confirmed"),
		"an unknown kind":  decide(firm, owner, "anything", "confirmed"),
		"words as the how": decide(firm, owner, "cell", "Paid Rs. 4,50,000"),
	} {
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Errorf("%s: %v", name, err)
		}
	}
	var detail string
	if err := a.QueryRow(ctx, `SELECT action || ' ' || detail::text FROM core.activity WHERE matter_id=$1`, matter).Scan(&detail); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(detail, `decision.made {"of": "`) || !strings.Contains(detail, `"on": "edit", "how": "accepted"`) {
		t.Errorf("logged %s", detail)
	}
}
