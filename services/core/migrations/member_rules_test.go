package migrations_test

import (
	"testing"

	"github.com/google/uuid"
)

// Matters are created and their members changed from Go now. Whatever core
// sends, only the matter's owner changes who is on it.
func TestOnlyTheOwnerChangesWhoIsOnAMatter(t *testing.T) {
	w := setup(t)
	add := "INSERT INTO core.matter_members (firm_id,matter_id,person_id,role) VALUES ($1,$2,$3,'editor')"
	w.must(w.member(w.asha, w.bilal, "viewer"))
	if err := w.exec(w.bilal, add, w.bilal.FirmID(), w.matter, w.bilal.PersonID()); err == nil {
		t.Error("a viewer added themself as an editor")
	}
	if err := w.exec(w.boss, add, w.boss.FirmID(), w.matter, w.boss.PersonID()); err == nil {
		t.Error("the admin added themself to a matter")
	}
	if n := w.changed(w.bilal, "UPDATE core.matter_members SET role = 'owner' WHERE matter_id = $1 AND person_id = $2", w.matter, w.bilal.PersonID()); n != 0 {
		t.Error("a viewer made themself owner")
	}
	if n := w.changed(w.bilal, "DELETE FROM core.matter_members WHERE matter_id = $1 AND person_id = $2", w.matter, w.asha.PersonID()); n != 0 {
		t.Error("a viewer removed the owner")
	}
	if err := w.member(w.asha, w.asha, nil); err == nil {
		t.Error("the only owner left the matter")
	}

	// A matter only for a client the person may see, and its creator owns it.
	mine, theirs := uuid.New(), uuid.New()
	w.must(w.newMatter(w.asha, mine, w.client, "Another", "contract"))
	if err := w.newMatter(w.bilal, theirs, w.client, "Not mine", "contract"); err != nil {
		t.Errorf("a viewer of one matter could not open another for the same client: %v", err)
	}
	if err := w.newMatter(w.outsider, uuid.New(), w.client, "x", "contract"); err == nil {
		t.Error("another firm created a matter for this client")
	}
	if err := w.newMatter(w.boss, uuid.New(), w.client, "x", "contract"); err == nil {
		t.Error("the admin created a matter for a client they may not see")
	}
	if w.count(w.asha, "matters") != 2 || w.count(w.bilal, "matters") != 2 {
		t.Errorf("Asha sees %d matters and Bilal %d, want 2 each", w.count(w.asha, "matters"), w.count(w.bilal, "matters"))
	}
}
