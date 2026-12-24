package migrations_test

import (
	"testing"

	"github.com/google/uuid"
)

// Core may now change a file's status and a few columns itself. The database
// still decides whose files those are.
func TestOnlyAnEditorChangesAFileAndNeverItsMatter(t *testing.T) {
	w := setup(t)
	file, other := uuid.New(), uuid.New()
	w.setupSQL("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,status) VALUES ($1,$2,$3,'a.pdf',1,$4,'needs_password')",
		file, w.asha.FirmID(), w.matter, w.asha.PersonID())
	set := `UPDATE core.files SET status = 'checking' WHERE id = $1`
	if n := w.changed(w.bilal, set, file); n != 0 {
		t.Error("a colleague outside the matter changed its file")
	}
	if n := w.changed(w.outsider, set, file); n != 0 {
		t.Error("another firm changed the file")
	}
	w.must(w.member(w.asha, w.bilal, "viewer"))
	if n := w.changed(w.bilal, set, file); n != 0 {
		t.Error("a viewer changed the file")
	}
	if n := w.changed(w.boss, set, file); n != 0 {
		t.Error("the admin, who is not on the matter, changed the file")
	}
	if n := w.changed(w.asha, set, file); n != 1 {
		t.Error("the owner could not change the file's status")
	}
	w.must(w.exec(w.asha, "SELECT core.create_matter($1,$2,'Another matter','litigation','','','')", other, w.client))
	for _, q := range []string{"UPDATE core.files SET matter_id = $2 WHERE id = $1", "UPDATE core.files SET firm_id = $2 WHERE id = $1",
		"UPDATE core.files SET uploaded_by = $2 WHERE id = $1", "UPDATE core.files SET fingerprint = '\\x00' WHERE id = $1 AND $2::uuid IS NOT NULL"} {
		if err := w.exec(w.asha, q, file, other); err == nil {
			t.Errorf("the owner may %s", q)
		}
	}
	// In the trash, a file is out of reach of every change.
	w.setupSQL("INSERT INTO core.deletions (firm_id,matter_id,client_id,file_id,matter,client,state,asked_by,erase_after) VALUES ($1,$2,$3,$4,'m','c','trash',$5,now()+interval '1 day')",
		w.asha.FirmID(), w.matter, w.client, file, w.asha.PersonID())
	if n := w.changed(w.asha, `UPDATE core.files SET status = 'needs_password' WHERE id = $1`, file); n != 0 {
		t.Error("a file in the trash was changed")
	}
}
