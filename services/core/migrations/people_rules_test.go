package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// People and groups are changed from Go now. These are the rules the database
// keeps for them, whatever core sends.
func TestThePeopleRulesHoldWhateverCoreSends(t *testing.T) {
	w := setup(t)
	f := w.boss.FirmID()

	// Only an admin adds people or groups.
	if err := w.exec(w.asha, "INSERT INTO core.people (id,firm_id,email,name,is_admin) VALUES ($1,$2,'new@example.test','',true)", uuid.New(), f); err == nil {
		t.Error("a lawyer added a person")
	}
	if err := w.exec(w.asha, "INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Tax')", uuid.New(), f); err == nil {
		t.Error("a lawyer added a group")
	}

	// The firm keeps an active admin, and someone made inactive is signed out.
	if err := w.exec(w.boss, "UPDATE core.people SET is_admin = false WHERE id = $1", w.boss.PersonID()); err == nil {
		t.Error("the last admin stopped being one")
	}
	w.setupSQL("INSERT INTO core.sessions (token_hash,firm_id,person_id) VALUES ('\\x01',$1,$2)", f, w.bilal.PersonID())
	w.must(w.exec(w.boss, "UPDATE core.people SET active = false WHERE id = $1", w.bilal.PersonID()))
	var left int
	w.must(w.admin.QueryRow(context.Background(), "SELECT count(*) FROM core.sessions WHERE person_id = $1", w.bilal.PersonID()).Scan(&left))
	if left != 0 {
		t.Errorf("someone made inactive still has %d sessions", left)
	}
	w.must(w.exec(w.boss, "UPDATE core.people SET active = true WHERE id = $1", w.bilal.PersonID()))

	// An admin never changes their own groups, nor puts one of our reviewers in one.
	group := uuid.New()
	w.must(w.exec(w.boss, "INSERT INTO core.groups (id,firm_id,name) VALUES ($1,$2,'Tax')", group, f))
	join := "INSERT INTO core.group_members (firm_id,group_id,person_id) VALUES ($1,$2,$3)"
	if err := w.exec(w.boss, join, f, group, w.boss.PersonID()); err == nil {
		t.Error("an admin put themself in a group")
	}
	reviewer := uuid.New()
	w.setupSQL("INSERT INTO core.people (id,firm_id,email,is_reviewer) VALUES ($1,$2,'reviewer@example.test',true)", reviewer, f)
	if err := w.exec(w.boss, join, f, group, reviewer); err == nil {
		t.Error("one of our reviewers was put in a firm's group")
	}
	w.must(w.exec(w.boss, join, f, group, w.asha.PersonID()))

	// A group the firm's directory keeps is changed only by user sync, even
	// when core says it is syncing.
	synced := uuid.New()
	w.setupSQL("INSERT INTO core.groups (id,firm_id,name,synced) VALUES ($1,$2,'From the directory',true)", synced, f)
	err := w.db.Write(context.Background(), w.boss, func(tx pgx.Tx) error {
		if _, err := tx.Exec(context.Background(), "SELECT set_config('app.sync','on',true)"); err != nil {
			return err
		}
		_, err := tx.Exec(context.Background(), join, f, synced, w.bilal.PersonID())
		return err
	})
	if err == nil {
		t.Error("core changed a directory group by saying it was syncing")
	}

	// A sync key's hash is never readable, even by an admin.
	w.must(w.exec(w.boss, "INSERT INTO core.sync_keys (id,firm_id,hash,created_by) VALUES ($1,$2,'\\x02',$3)", uuid.New(), f, w.boss.PersonID()))
	if err := w.exec(w.boss, "SELECT hash FROM core.sync_keys"); err == nil {
		t.Error("the admin read a sync key's hash")
	}
	if n := w.count(w.asha, "sync_keys WHERE true"); n != 0 {
		t.Errorf("a lawyer sees %d sync keys", n)
	}

	// A deleted group stays named by the walls that were lifted.
	wall := uuid.New()
	w.setupSQL("INSERT INTO core.ethical_walls (id,firm_id,group_id,client_id,reason,created_by,lifted_at,lifted_by) VALUES ($1,$2,$3,$4,'a test',$5,now(),$5)",
		wall, f, group, w.client, w.boss.PersonID())
	w.must(w.exec(w.boss, "DELETE FROM core.groups WHERE id = $1", group))
	var old *uuid.UUID
	w.must(w.admin.QueryRow(context.Background(), "SELECT old_group FROM core.ethical_walls WHERE id = $1", wall).Scan(&old))
	if old == nil || *old != group {
		t.Errorf("the lifted wall names %v, want the deleted group", old)
	}
}
