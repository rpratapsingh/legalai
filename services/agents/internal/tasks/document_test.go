package tasks

import (
	"context"
	"strings"
	"testing"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"legalai.local/legalai/services/agents/internal/written"
)

func loose(text string) string { return `{"text":"` + text + `","sources":[],"quote":""}` }

func (w *world) document() (title string, open int, blocks []written.Block) {
	w.t.Helper()
	if err := w.admin.QueryRow(context.Background(), `SELECT d.title, d.open, v.blocks FROM agents.written_documents d JOIN agents.written_versions v ON v.document_id=d.id AND v.number=d.version WHERE d.made_by=$1 AND d.added_at IS NULL`, w.asha).Scan(&title, &open, &blocks); err != nil {
		w.t.Fatal(err)
	}
	return title, open, blocks
}

func TestADocumentKeepsItsSourcesAndMarksTheRest(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='written_document', length='short', body='Write a letter to the drawer as a Word file'")
	w.say = []string{`I saw a secret. ~search_files {"query":"cheque"}`, "Dear drawer, here is a whole letter."}
	w.answers = []string{strings.Join([]string{loose("Dear Sir,"), para("Your cheque was returned unpaid.", "S1", "returned unpaid for want of funds"), loose("Send it to [[your address]]."),
		para("The cheque had no funds.", "S1", "returned unpaid for want of funds"), para("An invented thing.", "S1", "words that stand nowhere at all"), loose("In ALPHA v. BETA it was so held."), loose("Please pay at once.")}, ",")}
	state, seen := w.run(nil)
	if state != "answered" {
		t.Fatalf("%s:\n%s", state, seen)
	}
	title, open, blocks := w.document()
	var got []string
	for _, b := range blocks {
		got = append(got, b.State+": "+b.Text())
	}
	want(t, strings.Join(got, "\n"), "check: Dear Sir,\nsourced: Your cheque was returned unpaid.\ncheck: Send it to [[your address]].\nsourced: The cheque had no funds.\ncheck: Please pay at once.")
	if title != "Letter to the drawer" || open != 3 || blocks[1].Sources[0].PassageID != filePassage || blocks[2].Note != written.Gap {
		t.Errorf("%q, %d open, %+v", title, open, blocks)
	}
	// Everyone on the matter reads the thread and its turns, so no words may be there.
	if !strings.HasSuffix(seen, "written_document") || strings.Contains(seen, "secret") || strings.Contains(seen, "unpaid") {
		t.Errorf("the thread shows:\n%s", seen)
	}
	if n := w.one(`SELECT count(*) FROM agents.turns WHERE task_id=$1 AND content::text LIKE '%whole letter%'`); n != "0" {
		t.Error("a letter the model wrote too early was kept")
	}
	if asked := w.asked["document"]; len(asked) != 1 || !strings.Contains(asked[0], "one whole document") || !strings.Contains(asked[0], "Keep the document short") {
		t.Errorf("it was told %q", asked)
	}
	w.sql("UPDATE agents.tasks SET status='working'")
	w.ended = false
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
	var how string
	v, err := env.ExecuteActivity(Prefix+"Write", w.task.String())
	if err == nil {
		err = v.Get(&how)
	}
	if err != nil || how != "answered" || w.one(`SELECT count(*) FROM agents.written_documents WHERE task_id=$1`) != "1" {
		t.Errorf("written again: %s, %v", how, err)
	}
}

func TestADocumentTheSecondReaderDoubts(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='written_document', body='Write a letter'")
	w.say = []string{`search_files {"query":"cheque"}`, "DONE"}
	w.answers = []string{strings.Join([]string{loose("Dear Sir,"), para("The drawer meant to cheat.", "S1", "returned unpaid for want of funds")}, ",")}
	w.findings = []string{finding("1", "contradicted", "S1", "returned unpaid for want of funds", `{"text":"","sources":[],"quote":""}`)}
	if state, seen := w.run(nil); state != "answered" || !strings.Contains(seen, "second_reading:done 1 0 0") { // marked, not removed
		t.Fatalf("%s:\n%s", state, seen)
	}
	if _, open, blocks := w.document(); open != 2 || blocks[1].State != written.Check || blocks[1].Note != secondDoubts || len(blocks[1].Sources) != 1 {
		t.Errorf("%d open, %+v", open, blocks)
	}
	if n := w.one(`SELECT count(*) FROM agents.written_versions v JOIN agents.written_documents d ON d.id=v.document_id WHERE d.task_id=$1`); n != "1" {
		t.Error(n)
	}
}

// Without any paper a letter can still be written. All of it is for the lawyer to check.
func TestADocumentWithoutPapers(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='written_document', body='Write a letter'")
	w.say = []string{"DONE", "DONE"}
	w.answers = []string{loose("Dear Sir,")}
	if state, _ := w.run(nil); state != "answered" {
		t.Fatal(state)
	}
	if _, open, blocks := w.document(); open != 1 || len(blocks) != 1 {
		t.Errorf("%d open, %+v", open, blocks)
	}
}

func TestAStoppedDocumentIsNotWrittenAgain(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='written_document', body='Write a letter'")
	w.say = []string{`search_files {"query":"cheque"}`, "DONE"}
	w.answers = []string{loose("Dear Sir,")}
	w.onDraft = func() { w.sql("UPDATE agents.tasks SET status='stopped'") } // its file is erased meanwhile
	w.run(nil)
	if n := w.one(`SELECT count(*) FROM agents.written_documents WHERE task_id=$1`); n != "0" || len(w.asked["document"]) != 1 {
		t.Errorf("%s documents after %d writings", n, len(w.asked["document"]))
	}
}

func TestADocumentSaysEachThingOnce(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='written_document', body='Write a letter'")
	w.say = []string{`search_files {"query":"cheque"}`, "DONE"}
	paid, please := para("Your cheque was returned unpaid.", "S1", "returned unpaid for want of funds"), loose("We ask you to pay at once.")
	w.answers = []string{strings.Join([]string{loose("The first cheque"), paid, please, paid, please, loose("The first cheque"), paid}, ",")}
	if state, seen := w.run(nil); state != "answered" {
		t.Fatalf("%s:\n%s", state, seen)
	}
	if _, _, blocks := w.document(); len(blocks) != 4 { // a short line, such as a heading, may come twice
		t.Errorf("%d blocks: %+v", len(blocks), blocks)
	}
}
