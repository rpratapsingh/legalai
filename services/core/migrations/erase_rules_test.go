package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Erasing runs in Go now, as core_erase. Whatever core sends, it starts only what
// is due and not held, and reaches only a matter that is being erased.
func TestErasingReachesOnlyWhatIsBeingErased(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	f := w.boss.FirmID()
	keep := uuid.New()
	w.must(w.newMatter(w.asha, keep, w.client, "Kept matter", "litigation"))
	for _, m := range []uuid.UUID{w.matter, keep} {
		w.setupSQL("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,uploaded_by,status) VALUES ($1,$2,$3,'a.pdf',1,$4,'ready')", uuid.New(), f, m, w.asha.PersonID())
	}
	deletion := uuid.New()
	w.setupSQL("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,'trash',$5,$6,now() + interval '1 day')",
		deletion, f, w.matter, w.client, w.asha.PersonID(), w.boss.PersonID())

	as := func(q string, a ...any) (int64, error) {
		var n int64
		err := w.db.BeforeSignIn(ctx, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE core_erase"); err != nil {
				return err
			}
			done, err := tx.Exec(ctx, q, a...)
			n = done.RowsAffected()
			return err
		})
		return n, err
	}
	start := "UPDATE core.deletions SET state = 'erasing' WHERE id = $1"
	removeFiles := "DELETE FROM core.files WHERE matter_id = $1"

	if n, err := as(removeFiles, w.matter); err == nil && n > 0 {
		t.Error("files were removed before erasing began")
	}
	if _, err := as(start, deletion); err == nil {
		t.Error("erasing began before the time in the trash was over")
	}
	w.setupSQL("UPDATE core.deletions SET erase_after = now() - interval '1 minute' WHERE id = $1", deletion)
	hold := uuid.New()
	w.setupSQL("INSERT INTO core.legal_holds (id,firm_id,matter_id,name,client,reason,placed_by) VALUES ($1,$2,$3,'m','c','a test',$4)", hold, f, w.matter, w.boss.PersonID())
	if _, err := as(start, deletion); err == nil {
		t.Error("erasing began under a legal hold")
	}
	w.setupSQL("DELETE FROM core.legal_holds WHERE id = $1", hold)
	if _, err := as(start, deletion); err != nil {
		t.Fatalf("erasing did not begin when due: %v", err)
	}

	// Now the matter being erased, and nothing else.
	if n, err := as(removeFiles, keep); err == nil && n > 0 {
		t.Error("files of another matter were removed")
	}
	for name, q := range map[string]string{
		"read a matter's name":        "SELECT name FROM core.matters",
		"read a file's name":          "SELECT name FROM core.files",
		"write another kind of entry": "INSERT INTO core.activity (firm_id, person_id, matter_id, action) VALUES ('" + f.String() + "', '" + w.boss.PersonID().String() + "', '" + w.matter.String() + "', 'matter.opened')",
		"put it back in the trash":    "UPDATE core.deletions SET state = 'trash' WHERE id = '" + deletion.String() + "'",
		"read people":                 "SELECT email FROM core.people",
	} {
		if n, err := as(q); err == nil && n > 0 {
			t.Errorf("core_erase could %s", name)
		}
	}
	if n, err := as(removeFiles, w.matter); err != nil || n != 1 {
		t.Errorf("the matter's file was not removed: %d, %v", n, err)
	}
	if _, err := as("UPDATE core.deletions SET state = 'erased' WHERE id = $1", deletion); err != nil {
		t.Fatal(err)
	}
	if _, err := as(start, deletion); err == nil {
		t.Error("an erased deletion began again")
	}
	if n, err := as(removeFiles, keep); err == nil && n > 0 {
		t.Error("files were removed after erasing ended")
	}
}
