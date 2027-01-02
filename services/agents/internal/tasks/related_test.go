package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
)

func TestRelatedFilesAreAtMostTwoStepsAway(t *testing.T) {
	w := setup(t)
	var docs []*corepb.ReadyFile
	id := map[string]string{}
	for _, n := range []string{"lease", "amendment", "letter", "envelope", "guess", "gone"} {
		id[n] = uuid.NewString()
		if n != "gone" { // in the trash
			docs = append(docs, &corepb.ReadyFile{Id: id[n], Name: n + ".pdf"})
		}
	}
	w.a.Matters = listed{files: docs}
	for _, r := range [][4]string{{"amendment", "lease", "changes", "exact"}, {"amendment", "letter", "attached_to", "exact"}, {"letter", "envelope", "mentions", "exact"}, {"guess", "lease", "proves", "unclear"}, {"gone", "lease", "changes", "exact"}} {
		w.sql(`INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,in_file,passage_id,page,quote) VALUES ($1,gen_random_uuid(),$2,$3::uuid,$4,$5,$6,'run',$3::uuid,gen_random_uuid(),1,'q')`, w.firm, w.matter, id[r[0]], id[r[1]], r[2], r[3])
	}
	ctx := context.Background()
	who, matter, err := w.a.Base.Open(ctx, w.task.String())
	if err != nil {
		t.Fatal(err)
	}
	look := func(name string, only ...string) (outcome, error) {
		return w.a.relatedFiles(ctx, call{matter: matter, who: who, files: only, input: input{File: name}})
	}
	out, err := look("Lease.pdf")
	if err != nil || !strings.HasSuffix(out.text, ":\namendment.pdf changes lease.pdf.\namendment.pdf is attached to letter.pdf.") || out.summary != "2 files" || len(out.found) != 0 {
		t.Errorf("%q %q %v", out.text, out.summary, err)
	}
	var m mistake
	if _, err = look("gone.pdf"); !errors.As(err, &m) {
		t.Errorf("a file in the trash: %v", err)
	}
	// Only the files the lawyer chose.
	if out, err = look("lease.pdf", id["lease"], id["letter"]); err != nil || out.summary != "None known" {
		t.Errorf("outside the chosen files: %q %v", out.text, err)
	}
}
