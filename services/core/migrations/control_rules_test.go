package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Walls and holds run in Go now. Whatever core sends, the
// database keeps these rules.
func TestTheWallAndHoldRulesHoldWhateverCoreSends(t *testing.T) {
	w := setup(t)
	f, boss := w.boss.FirmID(), w.boss.PersonID()
	chief := scope(t, f, uuid.New()) // a second admin
	w.setupSQL("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,'chief@example.test',true)", chief.PersonID(), f)

	// Only an admin puts up a wall, in their own name, never against themselves.
	wall := "INSERT INTO core.ethical_walls (id,firm_id,person_id,client_id,reason,created_by) VALUES ($1,$2,$3,$4,'a test',$5)"
	if err := w.exec(w.asha, wall, uuid.New(), f, w.bilal.PersonID(), w.client, w.asha.PersonID()); err == nil {
		t.Error("a lawyer put up a wall")
	}
	if err := w.exec(w.boss, wall, uuid.New(), f, w.bilal.PersonID(), w.client, chief.PersonID()); err == nil {
		t.Error("an admin put up a wall in another admin's name")
	}
	if err := w.exec(w.boss, wall, uuid.New(), f, boss, w.client, boss); err == nil {
		t.Error("an admin put up a wall against themselves")
	}
	if err := w.exec(w.boss, "INSERT INTO core.ethical_walls (id,firm_id,person_id,client_id,reason,created_by,lifted_at) VALUES ($1,$2,$3,$4,'a test',$5,now())",
		uuid.New(), f, w.bilal.PersonID(), w.client, boss); err == nil {
		t.Error("core wrote a column it may not")
	}

	// The chief is walled from the client: they see neither it nor its walls, and cannot wall it again.
	against := uuid.New()
	w.must(w.exec(w.boss, wall, against, f, chief.PersonID(), w.client, boss))
	if n := w.count(chief, "ethical_walls"); n != 0 {
		t.Errorf("an admin sees %d walls against themselves", n)
	}
	var name *string
	w.must(w.db.Read(context.Background(), chief, func(tx pgx.Tx) error {
		return tx.QueryRow(context.Background(), "SELECT name FROM core.admin_clients WHERE id = $1", w.client).Scan(&name)
	}))
	if name != nil {
		t.Errorf("a walled admin reads the client's name %q", *name)
	}
	if err := w.exec(chief, wall, uuid.New(), f, w.bilal.PersonID(), w.client, chief.PersonID()); err == nil {
		t.Error("a walled admin put up a wall on the client")
	}
	if !w.refused(chief, "UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = $1", against) {
		t.Error("an admin lifted a wall against themselves")
	}
	if !w.refused(w.asha, "UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = $1", against) {
		t.Error("a lawyer lifted a wall")
	}

	w.must(w.exec(w.boss, "UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = core.me() WHERE id = $1", against))
	if !w.refused(w.boss, "UPDATE core.ethical_walls SET lifted_at = NULL, lifted_by = NULL WHERE id = $1", against) {
		t.Error("a lifted wall was put back up")
	}

	// Holds: an admin, in their own name, with names the database writes; lifting takes two admins.
	hold := uuid.New()
	place := "INSERT INTO core.legal_holds (id,firm_id,matter_id,reason,placed_by) VALUES ($1,$2,$3,'a test',$4)"
	if err := w.exec(w.asha, place, uuid.New(), f, w.matter, w.asha.PersonID()); err == nil {
		t.Error("a lawyer placed a hold")
	}
	if err := w.exec(w.boss, place, uuid.New(), f, w.matter, chief.PersonID()); err == nil {
		t.Error("a hold was placed in another admin's name")
	}
	if err := w.exec(w.boss, "INSERT INTO core.legal_holds (id,firm_id,matter_id,reason,placed_by,name,client) VALUES ($1,$2,$3,'a test',$4,'made up','made up')",
		uuid.New(), f, w.matter, boss); err == nil {
		t.Error("core named the matter of a hold itself")
	}
	w.must(w.exec(w.boss, place, hold, f, w.matter, boss))
	var held, client string
	w.must(w.admin.QueryRow(context.Background(), "SELECT name, client FROM core.legal_holds WHERE id = $1", hold).Scan(&held, &client))
	if held != "Sample matter" || client != "Sample Client" {
		t.Errorf("the hold names %q of %q", held, client)
	}
	lift := "UPDATE core.legal_holds SET lifted_by = core.me(), lifted_at = now() WHERE id = $1"
	if err := w.exec(w.boss, lift, hold); err == nil {
		t.Error("a hold was lifted without anyone asking first")
	}
	ask := "UPDATE core.legal_holds SET lift_asked_by = core.me(), lift_asked_at = now() WHERE id = $1"
	if !w.refused(w.asha, ask, hold) {
		t.Error("a lawyer asked to lift a hold")
	}
	w.must(w.exec(w.boss, ask, hold))
	if err := w.exec(w.boss, lift, hold); err == nil {
		t.Error("the admin who asked lifted the hold alone")
	}
	if err := w.exec(chief, "UPDATE core.legal_holds SET lift_asked_by = core.me(), lifted_by = core.me(), lifted_at = now() WHERE id = $1", hold); err == nil {
		t.Error("an admin rewrote who asked, and lifted the hold alone")
	}
	w.must(w.exec(chief, lift, hold))
	if !w.refused(chief, "UPDATE core.legal_holds SET lifted_at = NULL, lifted_by = NULL WHERE id = $1", hold) {
		t.Error("a lifted hold was put back")
	}
}
