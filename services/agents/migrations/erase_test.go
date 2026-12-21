package migrations_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type world struct {
	t                                       *testing.T
	db                                      *pgx.Conn
	firm, asha, client, project, other, doc uuid.UUID
}

func setup(t *testing.T) *world {
	ctx := context.Background()
	admin, _ := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close(ctx) })
	w := &world{t, db, uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()}
	w.sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	w.sql("INSERT INTO core.users (id,firm_id,email) VALUES ($1,$2,'a@f.test')", w.asha, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", w.client, w.firm, w.asha)
	w.sql("INSERT INTO core.projects (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','contract'),($2,$3,$4,'O','contract')", w.project, w.other, w.firm, w.client)
	return w
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) number(q string, a ...any) (n int) {
	w.t.Helper()
	if err := w.db.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// deletion returns one that is being erased, of the matter or of one file.
func (w *world) deletion(document *uuid.UUID, state string) uuid.UUID {
	id := uuid.New()
	w.sql("INSERT INTO core.deletions (id,firm_id,project_id,client_id,document_id,matter,client,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,$5,'P','C',$6,$7,$8,now())",
		id, w.firm, w.project, w.client, document, state, w.asha, uuid.New())
	return id
}

// A new table with a project_id that the erase function does not name would
// survive the deletion of its matter.
func TestEveryTableOfAMatterIsErased(t *testing.T) {
	w := setup(t)
	var body string
	if err := w.db.QueryRow(context.Background(), "SELECT prosrc FROM pg_proc WHERE oid='agents.erase(uuid,text[],boolean)'::regprocedure").Scan(&body); err != nil {
		t.Fatal(err)
	}
	rows, err := w.db.Query(context.Background(), "SELECT table_name FROM information_schema.columns WHERE table_schema='agents' AND column_name='project_id'")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) < 20 {
		t.Fatalf("found %d tables, %v", len(names), err)
	}
	for _, n := range names {
		if !strings.Contains(body, "'"+n+"'") {
			t.Errorf("agents.%s is not erased with its matter", n)
		}
	}
}

func (w *world) fill(project, doc, passage uuid.UUID) (task uuid.UUID) {
	task = uuid.New()
	date := uuid.New()
	w.sql("INSERT INTO agents.tasks (id,firm_id,project_id,thread_id,started_by,body,confirmed,recipe,recipe_version,status) VALUES ($1,$2,$3,$4,$5,'What does it say?',false,'r',1,'waiting')", task, w.firm, project, uuid.New(), w.asha)
	w.sql("INSERT INTO agents.turns (task_id,number,firm_id,project_id,content) VALUES ($1,1,$2,$3,'{\"text\":\"zanzibar\"}')", task, w.firm, project)
	w.sql("INSERT INTO agents.task_passages (task_id,label,firm_id,project_id,kind,passage_id,title,body,rank) VALUES ($1,1,$2,$3,'file',$4,'zanzibar.pdf','zanzibar',1),($1,2,$2,$3,'law',$5,'A v B','the law',2)", task, w.firm, project, passage, uuid.New())
	w.sql("INSERT INTO agents.events (task_id,number,firm_id,project_id,key,kind,data) VALUES ($1,1,$2,$3,'a','note','{\"text\":\"zanzibar\"}'), ($1,2,$2,$3,'b','paragraph',jsonb_build_object('text','The answer.','sources',jsonb_build_array(jsonb_build_object('passageId',$4::text,'title','zanzibar.pdf','quote','zanzibar'))))", task, w.firm, project, passage)
	w.sql("INSERT INTO agents.dates (id,firm_id,project_id,document_id,document_name,passage_id,page,position,day,no_year,written,sentence,kind) SELECT $1,$2,$3,$4,'zanzibar.pdf',$5,1,1,'2024-03-14',false,'14 March','zanzibar','event'", date, w.firm, project, doc, passage)
	return task
}

func TestErasingOneFileKeepsAnswersWithoutItsWords(t *testing.T) {
	w := setup(t)
	passage, otherPassage, otherDoc := uuid.New(), uuid.New(), uuid.New()
	task := w.fill(w.project, w.doc, passage)
	untouched := w.fill(w.project, otherDoc, otherPassage)
	ids := []string{passage.String()}
	erase := func(id uuid.UUID, count bool) int { return w.number("SELECT agents.erase($1,$2,$3)", id, ids, count) }

	for _, state := range []string{"trash", "restored"} {
		if n := erase(w.deletion(&w.doc, state), false); n != 0 {
			t.Errorf("a file that is %s was erased: %d", state, n)
		}
		w.sql("DELETE FROM core.deletions")
	}
	id := w.deletion(&w.doc, "erasing")
	if n := erase(id, true); n != 2 { // one task read it, one date came from it
		t.Errorf("counted %d", n)
	}
	if n := erase(id, false); n != 2 || erase(id, true) != 0 {
		t.Errorf("erased %d, and %d are left", n, erase(id, true))
	}
	for table, column := range map[string]string{"turns": "content", "events": "data", "task_passages": "body||title", "dates": "sentence"} {
		key, value := "task_id", task
		if table == "dates" {
			key, value = "document_id", w.doc
		}
		if n := w.number("SELECT count(*) FROM agents."+table+" WHERE "+key+"=$1 AND ("+column+")::text LIKE '%zanzibar%'", value); n != 0 {
			t.Errorf("%s still holds its words", table)
		}
	}
	if w.number("SELECT count(*) FROM agents.events WHERE task_id=$1 AND data->>'text'='The answer.' AND data->'sources'->0->>'title'='Erased file'", task) != 1 {
		t.Error("the answer should stay, with its source marked as erased")
	}
	if w.number("SELECT count(*) FROM agents.tasks WHERE id=$1 AND status='stopped'", task) != 1 || w.number("SELECT count(*) FROM agents.tasks WHERE id=$1 AND status='waiting'", untouched) != 1 {
		t.Error("only the task that read the file should stop")
	}
	if w.number("SELECT count(*) FROM agents.turns WHERE task_id=$1", untouched) != 1 || w.number("SELECT count(*) FROM agents.dates WHERE document_id=$1", otherDoc) != 1 || w.number("SELECT count(*) FROM agents.task_passages WHERE body='the law'") != 2 {
		t.Error("another file or the law was touched")
	}
}

func TestErasingAMatterLeavesTheOthers(t *testing.T) {
	w := setup(t)
	w.fill(w.project, w.doc, uuid.New())
	w.fill(w.other, uuid.New(), uuid.New())
	id := w.deletion(nil, "erasing")
	if n := w.number("SELECT agents.erase($1,'{}',true)", id); n != 7 {
		t.Errorf("counted %d rows", n)
	}
	w.sql("SELECT agents.erase($1,'{}',false)", id)
	for _, table := range []string{"tasks", "turns", "task_passages", "events", "dates"} {
		if a, b := w.number("SELECT count(*) FROM agents."+table+" WHERE project_id=$1", w.project), w.number("SELECT count(*) FROM agents."+table+" WHERE project_id=$1", w.other); a != 0 || b == 0 {
			t.Errorf("%s: %d left here, %d in the other matter", table, a, b)
		}
	}
	if w.number("SELECT agents.erase($1,'{}',false)", uuid.New()) != 0 {
		t.Error("an unknown deletion erased something")
	}
}

// A draft keeps its words when a file it used is erased, but loses the quote and
// must be checked again. It is no longer ready.
func TestErasingAFileReopensTheDraftsThatUsedIt(t *testing.T) {
	w := setup(t)
	passage, draft, section, run := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	w.sql("INSERT INTO agents.drafts (id,firm_id,project_id,title,item_id,version_id,template,recipe_version,started_by) VALUES ($1,$2,$3,'D',$1,$1,'T',1,$4)", draft, w.firm, w.project, w.asha)
	w.sql("INSERT INTO agents.draft_files VALUES ($1,$2,$3,$4,'zanzibar.pdf')", draft, w.firm, w.project, w.doc)
	w.sql("INSERT INTO agents.draft_runs (id,firm_id,project_id,draft_id,started_by,status) VALUES ($1,$2,$3,$4,$5,'done')", run, w.firm, w.project, draft, w.asha)
	w.sql("INSERT INTO agents.draft_sections (id,firm_id,project_id,draft_id,position,heading,version,status) VALUES ($1,$2,$3,$4,1,'H',1,'written')", section, w.firm, w.project, draft)
	w.sql("INSERT INTO agents.draft_blocks (id,firm_id,project_id,section_id,version,position,kind,text,sources) VALUES ($1,$2,$3,$4,1,1,'sourced','The rent is due.',jsonb_build_array(jsonb_build_object('passageId',$5::text,'title','zanzibar.pdf','quote','zanzibar'))), ($6,$2,$3,$4,1,2,'template','Firm words.','[]')", uuid.New(), w.firm, w.project, section, passage, uuid.New())
	w.sql("INSERT INTO agents.draft_edits (firm_id,project_id,draft_id,action,made_by) VALUES ($1,$2,$3,'ready',$4)", w.firm, w.project, draft, w.asha)
	w.sql("UPDATE agents.drafts SET ready_by=$1, ready_at=now()", w.asha)
	id, ids := w.deletion(&w.doc, "erasing"), []string{passage.String()}
	if n := w.number("SELECT agents.erase($1,$2,true)", id, ids); n != 2 {
		t.Errorf("counted %d", n)
	}
	w.sql("SELECT agents.erase($1,$2,false)", id, ids)
	if n := w.number("SELECT count(*) FROM agents.draft_blocks b, agents.drafts d WHERE d.ready_at IS NULL AND (b.kind='template' OR b.kind='check' AND b.text='The rent is due.' AND b.sources::text LIKE '%Erased file%' AND b.sources::text NOT LIKE '%zanzibar%')"); n != 2 || w.number("SELECT agents.erase($1,$2,true)", id, ids) != 0 {
		t.Errorf("%d blocks are as they should be", n)
	}
	w.sql("DELETE FROM core.deletions")
	whole := w.deletion(nil, "erasing")
	w.sql("SELECT agents.erase($1,'{}',false)", whole)
	if n := w.number("SELECT (SELECT count(*) FROM agents.drafts)+(SELECT count(*) FROM agents.draft_sections)+(SELECT count(*) FROM agents.draft_blocks)+(SELECT count(*) FROM agents.draft_runs)+(SELECT count(*) FROM agents.draft_edits)"); n != 0 {
		t.Errorf("%d rows of the matter are left", n)
	}
}

func TestErasingAContractRemovesItsReview(t *testing.T) {
	w := setup(t)
	for _, doc := range []uuid.UUID{w.doc, uuid.New()} {
		review, rule := uuid.New(), uuid.New()
		w.sql("INSERT INTO agents.contract_reviews (id,firm_id,project_id,document_id,document_name,pages,item_id,version_id,playbook,recipe_version,started_by) VALUES ($1,$2,$3,$4,'zanzibar.docx',1,$1,$1,'P',1,$5)", review, w.firm, w.project, doc, w.asha)
		w.sql("INSERT INTO agents.contract_runs (id,firm_id,project_id,review_id,started_by) VALUES ($1,$2,$3,$1,$4)", review, w.firm, w.project, w.asha)
		w.sql("INSERT INTO agents.contract_rules (id,firm_id,project_id,review_id,position,topic,want,fallback,never,clause,required,run_id) VALUES ($1,$2,$3,$4,1,'T','W','','','',false,$4)", rule, w.firm, w.project, review)
		w.sql("INSERT INTO agents.contract_quotes (rule_id,number,firm_id,project_id,review_id,quote,passage_id,page) VALUES ($1,1,$2,$3,$4,'zanzibar',$1,1)", rule, w.firm, w.project, review)
		w.sql("INSERT INTO agents.contract_edits (id,firm_id,project_id,review_id,rule_id,old_text,new_text,passage_id,page) VALUES ($1,$2,$3,$4,$1,'zanzibar','x',$1,1)", rule, w.firm, w.project, review)
		w.sql("INSERT INTO agents.contract_decisions (firm_id,project_id,review_id,rule_id,action,made_by) VALUES ($1,$2,$3,$4,'accepted',$5)", w.firm, w.project, review, rule, w.asha)
	}
	left := func() int {
		return w.number("SELECT (SELECT count(*) FROM agents.contract_reviews)+(SELECT count(*) FROM agents.contract_runs)+(SELECT count(*) FROM agents.contract_rules)+(SELECT count(*) FROM agents.contract_quotes)+(SELECT count(*) FROM agents.contract_edits)+(SELECT count(*) FROM agents.contract_decisions)")
	}
	one := w.deletion(&w.doc, "erasing")
	if n := w.number("SELECT agents.erase($1,'{}',true)", one); n != 1 {
		t.Errorf("counted %d", n)
	}
	w.sql("SELECT agents.erase($1,'{}',false)", one)
	if left() != 6 { // the other contract keeps its review
		t.Errorf("%d rows are left after one file", left())
	}
	w.sql("DELETE FROM core.deletions")
	w.sql("SELECT agents.erase($1,'{}',false)", w.deletion(nil, "erasing"))
	if left() != 0 {
		t.Errorf("%d rows are left after the matter", left())
	}
}
