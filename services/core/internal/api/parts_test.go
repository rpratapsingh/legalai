package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/services/core/internal/filejobs"
)

func (v *vault) jobs() *filejobs.Server { return &filejobs.Server{DB: v.db, Key: v.key} }

// checked is ingest's check telling core what a file really is.
func (v *vault) checked(file, kind string) {
	v.t.Helper()
	if _, err := v.jobs().ReportProgress(context.Background(), &corepb.ReportProgressRequest{FileId: file, Status: "checking", Kind: kind}); err != nil {
		v.t.Fatal(err)
	}
}

func (v *vault) part(of, name, path string) (string, bool) {
	v.t.Helper()
	id := uuid.NewSHA1(uuid.MustParse(of), []byte(name)).String()
	got, err := v.jobs().AddPart(context.Background(), &corepb.AddPartRequest{FileId: of, PartId: id, Name: name, Path: path, Bytes: 10})
	if err != nil {
		v.t.Fatal(err)
	}
	return id, got.Added
}

func TestAZipsPartsJoinItsMatterAndFolder(t *testing.T) {
	v := newVault(t)
	box := v.file(v.matter, "Invented papers.zip", "checking")
	v.sql("UPDATE core.files SET path='Inbox' WHERE id=$1", box)
	v.checked(box, "archive")
	letter, added := v.part(box, "claim.pdf", "02 Letters")
	if !added {
		t.Fatal("a part of a zip was not added")
	}
	if got := v.one("SELECT matter_id::text||' '||status||' '||path||' '||part_of::text FROM core.files WHERE id=$1", letter); got != v.matter+" uploading Inbox/02 Letters "+box {
		t.Errorf("the part is %s", got)
	}
	// The same part again, as a retried step sends it, adds nothing.
	if _, added := v.part(box, "claim.pdf", "02 Letters"); !added {
		t.Error("a retried part was refused")
	}
	if got := v.one("SELECT count(*)::text FROM core.files WHERE part_of=$1", box); got != "1" {
		t.Errorf("%s parts after a retry", got)
	}
	if got := v.one("SELECT count(*)::text FROM core.activity WHERE action='file.added' AND detail->>'from'=$1", box); got != "1" {
		t.Errorf("%s activity entries for the part", got)
	}
	var list MatterFileList
	_ = json.Unmarshal([]byte(v.ok(200, v.asha, "GET", v.matter+"/files", "")), &list)
	for _, f := range list.Files {
		if f.Id.String() == letter && (f.Path != "Inbox/02 Letters" || f.PartOf == nil || f.PartOf.String() != box) {
			t.Errorf("listed as %+v", f)
		}
	}
}

func TestOnlyZipsAndEmailsHaveParts(t *testing.T) {
	v := newVault(t)
	pdf := v.file(v.matter, "notice.pdf", "checking")
	v.checked(pdf, "pdf")
	if _, added := v.part(pdf, "hidden.pdf", ""); added {
		t.Error("a PDF was given a part")
	}
	// A file's kind is set once, by the check, and never changed after.
	v.checked(pdf, "archive")
	if got := v.one("SELECT kind FROM core.files WHERE id=$1", pdf); got != "pdf" {
		t.Errorf("the kind changed to %s", got)
	}
}

func TestAZipInsideZipsStopsAtThreeDeep(t *testing.T) {
	v := newVault(t)
	outer := v.file(v.matter, "a.zip", "checking")
	v.checked(outer, "archive")
	at, depth := outer, 1
	for {
		inner, added := v.part(at, "inner.zip", "")
		if !added {
			break
		}
		v.checked(inner, "archive")
		at, depth = inner, depth+1
		if depth > 10 {
			t.Fatal("zips nest without end")
		}
	}
	if depth != 4 {
		t.Errorf("nesting stopped at %d files deep, want 4", depth)
	}
}

func TestAPartCannotClimbOutOfItsFolder(t *testing.T) {
	v := newVault(t)
	box := v.file(v.matter, "b.zip", "checking")
	v.checked(box, "archive")
	for _, path := range []string{"../elsewhere", "/root"} {
		if _, err := v.jobs().AddPart(context.Background(), &corepb.AddPartRequest{FileId: box, PartId: uuid.NewString(), Name: "x.pdf", Path: path, Bytes: 1}); err == nil {
			t.Errorf("the path %q was let through", path)
		}
	}
}

func TestAFolderUploadKeepsItsPath(t *testing.T) {
	v := newVault(t)
	var made Upload
	_ = json.Unmarshal([]byte(v.ok(201, v.asha, "POST", v.matter+"/files", `{"name":"claim.pdf","bytes":5,"path":" Invented papers / 02 Letters/ "}`)), &made)
	if got := v.one("SELECT path FROM core.files WHERE id=$1", made.Id.String()); got != "Invented papers/02 Letters" {
		t.Errorf("the path is %q", got)
	}
	for _, body := range []string{`{"name":"a.pdf","bytes":5,"path":"../up"}`, `{"name":"run.exe","bytes":5}`} {
		v.ok(400, v.asha, "POST", v.matter+"/files", body)
	}
	for _, name := range []string{"ledger.xlsx", "deck.pptx", "photo.JPG", "mail.eml", "papers.zip"} {
		v.ok(201, v.asha, "POST", v.matter+"/files", `{"name":"`+name+`","bytes":5}`)
	}
}
