package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
)

// The library's steps run in Go now, so core may write its tables. Each rule
// below is held by the database too: a bug in Go cannot get around it.
func TestTheLibraryRulesHoldWhateverCoreSends(t *testing.T) {
	w := setup(t)
	w.setupSQL("UPDATE core.people SET is_library_approver = true WHERE id = $1", w.bilal.PersonID())
	item, v1, v2 := uuid.New(), uuid.New(), uuid.New()
	w.must(w.exec(w.asha, "INSERT INTO core.library_items (id,firm_id,kind,owner_id) VALUES ($1,$2,'clause',$3)", item, w.asha.FirmID(), w.asha.PersonID()))
	if err := w.exec(w.asha, "INSERT INTO core.library_items (id,firm_id,kind,owner_id) VALUES ($1,$2,'clause',$3)", uuid.New(), w.asha.FirmID(), w.bilal.PersonID()); err == nil {
		t.Error("an item was added in a colleague's name")
	}
	add := "INSERT INTO core.library_versions (id,firm_id,item_id,number,title,body,made_by) VALUES ($1,$2,$3,$4,'Notice','{}',$5)"
	w.must(w.exec(w.asha, add, v1, w.asha.FirmID(), item, 1, w.asha.PersonID()))
	if err := w.exec(w.boss, add, uuid.New(), w.boss.FirmID(), item, 2, w.boss.PersonID()); err == nil {
		t.Error("someone added a version to an item nobody approved, that they cannot see")
	}
	if err := w.exec(w.outsider, add, uuid.New(), w.outsider.FirmID(), item, 2, w.outsider.PersonID()); err == nil {
		t.Error("another firm added a version")
	}

	// Refused means an error, or no row changed because the row rules hid it.
	refused := func(who string, s authz.AccessScope, q string, a ...any) {
		t.Helper()
		var n int64
		err := w.db.Write(context.Background(), s, func(tx pgx.Tx) error {
			done, err := tx.Exec(context.Background(), q, a...)
			n = done.RowsAffected()
			return err
		})
		if err == nil && n > 0 {
			t.Errorf("%s was allowed", who)
		}
	}
	decide := "UPDATE core.library_versions SET state = 'approved', decided_by = core.me(), decided_at = now(), review_by = current_date + 30 WHERE id = $1"
	refused("a lawyer approving", w.asha, decide, v1)
	refused("an admin approving", w.boss, decide, v1)
	refused("a lawyer setting the live version", w.asha, "UPDATE core.library_items SET live_version = $2 WHERE id = $1", item, v1)
	refused("the approver making a suggested version live", w.bilal, "UPDATE core.library_items SET live_version = $2 WHERE id = $1", item, v1)
	refused("someone else withdrawing", w.bilal, "UPDATE core.library_versions SET state = 'withdrawn' WHERE id = $1", v1)
	refused("changing the words", w.asha, "UPDATE core.library_versions SET title = 'x' WHERE id = $1", v1)
	w.must(w.exec(w.bilal, decide, v1))
	w.must(w.exec(w.bilal, "UPDATE core.library_items SET live_version = $2 WHERE id = $1", item, v1))

	// The approver's own suggestion: someone else decides.
	w.must(w.exec(w.bilal, add, v2, w.bilal.FirmID(), item, 2, w.bilal.PersonID()))
	refused("an author approving their own version", w.bilal, decide, v2)
	refused("a lawyer retiring", w.asha, "UPDATE core.library_items SET retired_at = now() WHERE id = $1", item)
	refused("a colleague taking the item", w.boss, "UPDATE core.library_items SET owner_id = $2 WHERE id = $1", item, w.boss.PersonID())
	w.must(w.exec(w.asha, "UPDATE core.library_items SET owner_id = $2 WHERE id = $1", item, w.bilal.PersonID()))

	// Only an admin marks an approver, and never one of our reviewers.
	if n := w.changed(w.asha, "UPDATE core.people SET is_library_approver = true WHERE id = $1", w.asha.PersonID()); n != 0 {
		t.Error("a lawyer made themself an approver")
	}
	if n := w.changed(w.boss, "UPDATE core.people SET is_library_approver = true WHERE id = $1", w.asha.PersonID()); n != 1 {
		t.Error("the admin could not mark an approver")
	}
	for _, q := range []string{"UPDATE core.people SET email = 'x@example.test' WHERE id = $1", "UPDATE core.people SET is_reviewer = true WHERE id = $1",
		"UPDATE core.people SET firm_id = gen_random_uuid() WHERE id = $1"} {
		if err := w.exec(w.boss, q, w.asha.PersonID()); err == nil {
			t.Errorf("the admin may %s", q)
		}
	}
}
