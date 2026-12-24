package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// The trash and deletion requests run in Go now. Whatever core sends, only
// these steps are allowed.
func TestTheDeletionRulesHoldWhateverCoreSends(t *testing.T) {
	w := setup(t)
	f := w.asha.FirmID()
	file := uuid.New()
	w.setupSQL("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,status) VALUES ($1,$2,$3,'a.pdf',1,$4,'ready')", file, f, w.matter, w.asha.PersonID())
	w.must(w.member(w.asha, w.bilal, "viewer"))
	if err := w.exec(w.asha, "INSERT INTO core.deletions (firm_id,matter_id,file_id,state,asked_by,matter,client,client_id) VALUES ($1,$2,$3,'trash',$4,'made up','made up',$5)",
		f, w.matter, file, w.asha.PersonID(), w.client); err == nil {
		t.Error("core named the matter of a deletion itself")
	}
	trash := "INSERT INTO core.deletions (firm_id,matter_id,file_id,state,asked_by) VALUES ($1,$2,$3,'trash',$4)"
	if err := w.exec(w.bilal, trash, f, w.matter, file, w.bilal.PersonID()); err == nil {
		t.Error("a viewer trashed a file")
	}
	if err := w.exec(w.asha, trash, f, w.matter, file, w.bilal.PersonID()); err == nil {
		t.Error("a file was trashed in a colleague's name")
	}
	ask := "INSERT INTO core.deletions (firm_id,matter_id,state,asked_by) VALUES ($1,$2,'asked',$3)"
	if err := w.exec(w.bilal, ask, f, w.matter, w.bilal.PersonID()); err == nil {
		t.Error("a viewer asked for the matter to be deleted")
	}

	// The database writes the names, whatever core sends.
	w.must(w.exec(w.asha, trash, f, w.matter, file, w.asha.PersonID()))
	var name string
	w.must(w.admin.QueryRow(context.Background(), "SELECT matter FROM core.deletions WHERE file_id = $1", file).Scan(&name))
	if name != "Sample matter" {
		t.Errorf("the record names the matter %q", name)
	}
	if !w.refused(w.bilal, "UPDATE core.deletions SET state = 'restored' WHERE file_id = $1", file) {
		t.Error("a viewer restored a file")
	}

	// An admin decides, but not on their own request, nor as a lawyer.
	w.must(w.exec(w.asha, ask, f, w.matter, w.asha.PersonID()))
	var id uuid.UUID
	w.must(w.admin.QueryRow(context.Background(), "SELECT id FROM core.deletions WHERE matter_id = $1 AND state = 'asked'", w.matter).Scan(&id))
	approve := "UPDATE core.deletions SET state = 'trash', decided_by = core.me(), decided_at = now(), erase_after = now() + interval '30 days' WHERE id = $1"
	if err := w.exec(w.asha, approve, id); err == nil {
		t.Error("the owner approved their own request")
	}
	if !w.refused(w.outsider, approve, id) {
		t.Error("another firm approved")
	}
	w.setupSQL("INSERT INTO core.legal_holds (id,firm_id,matter_id,name,client,reason,placed_by) VALUES ($1,$2,$3,'m','c','a test',$4)", uuid.New(), f, w.matter, w.boss.PersonID())
	if err := w.exec(w.boss, approve, id); err == nil {
		t.Error("a matter under a legal hold went to the trash")
	}
	w.setupSQL("DELETE FROM core.legal_holds")
	w.setupSQL("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'a test',$4)", f, w.boss.PersonID(), w.matter, w.asha.PersonID())
	if !w.refused(w.boss, approve, id) {
		t.Error("an admin walled from the matter approved its deletion")
	}
	w.setupSQL("UPDATE core.ethical_walls SET lifted_at = now(), lifted_by = $1", w.asha.PersonID())
	w.must(w.exec(w.boss, approve, id))
	if n := w.count(w.asha, "matters"); n != 0 {
		t.Errorf("the owner still opens %d matters once it is in the trash", n)
	}
}

// refused: an error, or no row changed because the row rules hid it.
func (w *world) refused(s authz.AccessScope, q string, a ...any) bool {
	var n int64
	err := w.db.Write(context.Background(), s, func(tx pgx.Tx) error {
		done, err := tx.Exec(context.Background(), q, a...)
		n = done.RowsAffected()
		return err
	})
	return err != nil || n == 0
}
