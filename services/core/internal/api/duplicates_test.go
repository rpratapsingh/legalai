package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"go.temporal.io/sdk/client"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/services/core/internal/filejobs"
)

// note is ingest telling core the fingerprint of a file it has just scanned.
func (v *vault) note(file, content string) string {
	v.t.Helper()
	sum := sha256.Sum256([]byte(content))
	jobs := &filejobs.Server{DB: v.db, Key: v.key}
	got, err := jobs.NoteFingerprint(context.Background(), &corepb.NoteFingerprintRequest{FileId: file, Sha256: sum[:]})
	if err != nil {
		v.t.Fatal(err)
	}
	return got.SameAs
}

func (v *vault) listed(matter, file string) MatterFile {
	v.t.Helper()
	var list MatterFileList
	_ = json.Unmarshal([]byte(v.ok(200, v.asha, "GET", matter+"/files", "")), &list)
	for _, f := range list.Files {
		if f.Id.String() == file {
			return f
		}
	}
	v.t.Fatalf("%s is not listed", file)
	return MatterFile{}
}

func TestACopyInTheSameMatterIsNotRead(t *testing.T) {
	v := newVault(t)
	first := v.file(v.matter, "notice.pdf", "checking")
	if got := v.note(first, "notice"); got != "" {
		t.Fatalf("the first file copies %s", got)
	}
	again := v.file(v.matter, "notice (1).pdf", "checking")
	if got := v.note(again, "notice"); got != first {
		t.Fatalf("the second upload copies %q, want %s", got, first)
	}
	if got := v.one("SELECT status FROM core.files WHERE id=$1", again); got != "duplicate" {
		t.Errorf("the copy is %s", got)
	}
	if got := v.listed(v.matter, again).SameAs; got == nil || got.Id.String() != first || got.Name != "notice.pdf" {
		t.Errorf("the list says the copy is the same as %+v", got)
	}
	// The same bytes in another matter tell nothing about this one.
	elsewhere := v.file(v.other, "notice.pdf", "checking")
	if got := v.note(elsewhere, "notice"); got != "" {
		t.Errorf("a file in another matter copies %s", got)
	}
	// A retried check finds the copy again and moves it nowhere.
	if got := v.note(again, "notice"); got != first {
		t.Errorf("checked again, the copy copies %q", got)
	}
	jobs := &filejobs.Server{DB: v.db, Key: v.key}
	if _, err := jobs.ReportProgress(context.Background(), &corepb.ReportProgressRequest{FileId: again, Status: "checking"}); err != nil {
		t.Errorf("progress on a copy: %v", err)
	}
	if got := v.one("SELECT status FROM core.files WHERE id=$1", again); got != "duplicate" {
		t.Errorf("progress made the copy %s", got)
	}
}

func TestFailedAndTrashedFilesAreNotOriginals(t *testing.T) {
	v := newVault(t)
	broken := v.file(v.matter, "a.pdf", "checking")
	v.note(broken, "broken")
	v.sql("UPDATE core.files SET status='failed' WHERE id=$1", broken)
	if got := v.note(v.file(v.matter, "a.pdf", "checking"), "broken"); got != "" {
		t.Errorf("a copy of a failed file copies %s", got)
	}

	first := v.file(v.matter, "b.pdf", "checking")
	v.note(first, "b")
	v.sql("UPDATE core.files SET status='ready' WHERE id=$1", first)
	copied := v.file(v.matter, "b.pdf", "checking")
	v.note(copied, "b")
	v.ok(204, v.asha, "PUT", v.matter+"/trash/"+first, "")
	if got := v.listed(v.matter, copied).SameAs; got != nil {
		t.Errorf("the list names a file in the trash: %+v", got)
	}
	// With the first in the trash and the second only a copy, a third is read.
	if got := v.note(v.file(v.matter, "b.pdf", "checking"), "b"); got != "" {
		t.Errorf("a third upload copies %s", got)
	}
}

func TestTwoCopiesAtOnceMakeOneDuplicate(t *testing.T) {
	v := newVault(t)
	ids := []string{v.file(v.matter, "c.pdf", "checking"), v.file(v.matter, "c.pdf", "checking"), v.file(v.matter, "c.pdf", "checking")}
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Go(func() { v.note(id, "same") })
	}
	wg.Wait()
	if got := v.one("SELECT count(*)::text FROM core.files WHERE status='duplicate' AND matter_id=$1", v.matter); got != "2" {
		t.Errorf("%s copies, want 2", got)
	}
	if got := v.one("SELECT count(DISTINCT same_as)::text FROM core.files WHERE status='duplicate' AND matter_id=$1", v.matter); got != "1" {
		t.Errorf("the copies point at %s files, want 1", got)
	}
}

func TestReadingACopyAnyway(t *testing.T) {
	v := newVault(t)
	first := v.file(v.matter, "d.pdf", "checking")
	v.note(first, "d")
	v.sql("UPDATE core.files SET status='ready' WHERE id=$1", first)
	copied := v.file(v.matter, "d.pdf", "checking")
	v.note(copied, "d")

	v.ok(404, v.vera, "POST", v.matter+"/files/"+copied+"/read", "")  // a viewer
	v.ok(404, v.bilal, "POST", v.matter+"/files/"+copied+"/read", "") // outside the matter
	v.ok(404, v.asha, "POST", v.matter+"/files/"+first+"/read", "")   // not a copy

	v.temporal.err = errors.New("no queue")
	v.ok(500, v.asha, "POST", v.matter+"/files/"+copied+"/read", "")
	if got := v.one("SELECT status || ' ' || same_as FROM core.files WHERE id=$1", copied); got != "duplicate "+first {
		t.Errorf("after a lost start the file is %q", got)
	}

	v.temporal.err, v.temporal.told = nil, nil
	v.ok(202, v.asha, "POST", v.matter+"/files/"+copied+"/read", "")
	if got := v.one("SELECT status || ' ' || coalesce(same_as::text, 'none') FROM core.files WHERE id=$1", copied); got != "checking none" {
		t.Errorf("the file is %q", got)
	}
	if o, ok := v.temporal.told[0].(client.StartWorkflowOptions); !ok || o.ID != "document-"+copied+"-copy" {
		t.Errorf("started %v", v.temporal.told)
	}
	if got := v.one("SELECT string_agg(action, ' ') FROM core.activity WHERE matter_id=$1", v.matter); !strings.Contains(got, "file.read_anyway") {
		t.Errorf("the log has %s", got)
	}
	// Its fingerprint is kept, so the new run reads it.
	if got := v.note(copied, "d"); got != "" {
		t.Errorf("read anyway, it still copies %s", got)
	}
}
