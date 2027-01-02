package migrations_test

import (
	"context"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/internal/erasing"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type world struct {
	t                                      *testing.T
	db                                     *pgx.Conn
	firm, asha, client, matter, other, doc uuid.UUID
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
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'a@f.test')", w.asha, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", w.client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','contract'),($2,$3,$4,'O','contract')", w.matter, w.other, w.firm, w.client)
	return w
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.db.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}

// erase runs the agents' part of erasing, as the erasing job does.
func (w *world) erase(deletion uuid.UUID, passages []string, countOnly bool) int {
	w.t.Helper()
	n, err := erasing.Agents(context.Background(), w.db, deletion, passages, countOnly)
	if err != nil {
		w.t.Fatal(err)
	}
	return int(n)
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
	w.sql("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,file_id,matter,client,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,$5,'P','C',$6,$7,$8,now())",
		id, w.firm, w.matter, w.client, document, state, w.asha, uuid.New())
	return id
}

// A new table with a matter_id that erasing does not name would survive the
// deletion of its matter.
func TestEveryTableOfAMatterIsErased(t *testing.T) {
	w := setup(t)
	rows, err := w.db.Query(context.Background(), "SELECT table_name FROM information_schema.columns WHERE table_schema='agents' AND column_name='matter_id'")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) < 20 {
		t.Fatalf("found %d tables, %v", len(names), err)
	}
	for _, n := range names {
		if !slices.Contains(erasing.Tables, n) {
			t.Errorf("agents.%s is not erased with its matter: add it to erasing.Tables", n)
		}
	}
}

func (w *world) fill(matter, doc, passage uuid.UUID) (task uuid.UUID) {
	task = uuid.New()
	date := uuid.New()
	w.sql("INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version,status) VALUES ($1,$2,$3,$4,$5,'What does it say?',false,'r',1,'waiting')", task, w.firm, matter, uuid.New(), w.asha)
	w.sql("INSERT INTO agents.turns (task_id,number,firm_id,matter_id,content) VALUES ($1,1,$2,$3,'{\"text\":\"zanzibar\"}')", task, w.firm, matter)
	w.sql("INSERT INTO agents.task_passages (task_id,label,firm_id,matter_id,kind,passage_id,title,body,rank) VALUES ($1,1,$2,$3,'file',$4,'zanzibar.pdf','zanzibar',1),($1,2,$2,$3,'law',$5,'A v B','the law',2)", task, w.firm, matter, passage, uuid.New())
	w.sql("INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) VALUES ($1,1,$2,$3,'a','note','{\"text\":\"zanzibar\"}'), ($1,2,$2,$3,'b','paragraph',jsonb_build_object('text','The answer.','sources',jsonb_build_array(jsonb_build_object('passageId',$4::text,'title','zanzibar.pdf','quote','zanzibar'))))", task, w.firm, matter, passage)
	w.sql("INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) SELECT task_id,3,firm_id,matter_id,'c','counterpoint',data||jsonb_build_object('text','Their point.','counterpoint',jsonb_build_object('strength','fair','reply',data)) FROM agents.events WHERE task_id=$1 AND number=2", task)
	w.sql("INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence,kind) SELECT $1,$2,$3,$4,'zanzibar.pdf',$5,1,1,'2024-03-14',false,'14 March','zanzibar','event'", date, w.firm, matter, doc, passage)
	w.sql("INSERT INTO agents.facts (id,firm_id,matter_id,text,state,saved_by,sources) VALUES (gen_random_uuid(),$1,$2,'zanzibar','saved',$3,jsonb_build_array(jsonb_build_object('passageId',$4::text,'title','zanzibar.pdf','page',1)))", w.firm, matter, w.asha, passage)
	return task
}

func TestErasingOneFileKeepsAnswersWithoutItsWords(t *testing.T) {
	w := setup(t)
	passage, otherPassage, otherDoc := uuid.New(), uuid.New(), uuid.New()
	task := w.fill(w.matter, w.doc, passage)
	untouched := w.fill(w.matter, otherDoc, otherPassage)
	// It only listed the files, and the list says what each is about.
	w.sql("INSERT INTO agents.steps (id,firm_id,matter_id,task_id,turn,position,call_id,tool,input,status,result) VALUES (gen_random_uuid(),$1,$2,$3,1,1,'c','list_files','{}','done','zanzibar.pdf: about zanzibar'),(gen_random_uuid(),$1,$2,$3,1,2,'d','search_files','{}','done','1 passage.')", w.firm, w.matter, untouched)
	ids := []string{passage.String()}
	erase := func(id uuid.UUID, count bool) int { return w.erase(id, ids, count) }

	for _, state := range []string{"trash", "restored"} {
		if n := erase(w.deletion(&w.doc, state), false); n != 0 {
			t.Errorf("a file that is %s was erased: %d", state, n)
		}
		w.sql("DELETE FROM core.deletions")
	}
	id := w.deletion(&w.doc, "erasing")
	if n := erase(id, true); n != 3 { // one task read it, one date and one fact came from it
		t.Errorf("counted %d", n)
	}
	if n := erase(id, false); n != 3 || erase(id, true) != 0 {
		t.Errorf("erased %d, and %d are left", n, erase(id, true))
	}
	if w.number("SELECT count(*) FROM agents.facts") != 1 {
		t.Error("the fact that came from the file should go, and only that one")
	}
	for table, column := range map[string]string{"turns": "content", "events": "data", "task_passages": "body||title", "dates": "sentence"} {
		key, value := "task_id", task
		if table == "dates" {
			key, value = "file_id", w.doc
		}
		if n := w.number("SELECT count(*) FROM agents."+table+" WHERE "+key+"=$1 AND ("+column+")::text LIKE '%zanzibar%'", value); n != 0 {
			t.Errorf("%s still holds its words", table)
		}
	}
	if w.number("SELECT count(*) FROM agents.events WHERE task_id=$1 AND data->>'text'='Their point.' AND data->'sources'->0->>'title'='Erased file' AND data->'counterpoint'->'reply'->'sources'->0->>'title'='Erased file'", task) != 1 {
		t.Error("the point of a counterview was lost, or it still names the file")
	}
	if w.number("SELECT count(*) FROM agents.events WHERE task_id=$1 AND data->>'text'='The answer.' AND data->'sources'->0->>'title'='Erased file'", task) != 1 {
		t.Error("the answer should stay, with its source marked as erased")
	}
	if w.number("SELECT count(*) FROM agents.tasks WHERE id=$1 AND status='stopped'", task) != 1 || w.number("SELECT count(*) FROM agents.tasks WHERE id=$1 AND status='waiting'", untouched) != 1 {
		t.Error("only the task that read the file should stop")
	}
	if w.number("SELECT count(*) FROM agents.steps WHERE result LIKE '%zanzibar%'") != 0 || w.number("SELECT count(*) FROM agents.steps WHERE task_id=$1 AND result='1 passage.'", untouched) != 1 {
		t.Error("a saved list of files should lose its words, and another step should keep its own")
	}
	if w.number("SELECT count(*) FROM agents.turns WHERE task_id=$1", untouched) != 1 || w.number("SELECT count(*) FROM agents.dates WHERE file_id=$1", otherDoc) != 1 || w.number("SELECT count(*) FROM agents.task_passages WHERE body='the law'") != 2 {
		t.Error("another file or the law was touched")
	}
}

func TestErasingAMatterLeavesTheOthers(t *testing.T) {
	w := setup(t)
	w.fill(w.matter, w.doc, uuid.New())
	w.fill(w.other, uuid.New(), uuid.New())
	id := w.deletion(nil, "erasing")
	if n := w.erase(id, nil, true); n != 9 {
		t.Errorf("counted %d rows", n)
	}
	w.erase(id, nil, false)
	for _, table := range []string{"tasks", "turns", "task_passages", "events", "dates"} {
		if a, b := w.number("SELECT count(*) FROM agents."+table+" WHERE matter_id=$1", w.matter), w.number("SELECT count(*) FROM agents."+table+" WHERE matter_id=$1", w.other); a != 0 || b == 0 {
			t.Errorf("%s: %d left here, %d in the other matter", table, a, b)
		}
	}
	if w.erase(uuid.New(), nil, false) != 0 {
		t.Error("an unknown deletion erased something")
	}
}

// A draft keeps its words when a file it used is erased, but loses the quote and
// must be checked again. It is no longer ready.
func TestErasingAFileReopensTheDraftsThatUsedIt(t *testing.T) {
	w := setup(t)
	passage, draft, section, run := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	w.sql("INSERT INTO agents.drafts (id,firm_id,matter_id,title,item_id,version_id,template,recipe_version,started_by) VALUES ($1,$2,$3,'D',$1,$1,'T',1,$4)", draft, w.firm, w.matter, w.asha)
	w.sql("INSERT INTO agents.draft_files VALUES ($1,$2,$3,$4,'zanzibar.pdf')", draft, w.firm, w.matter, w.doc)
	w.sql("INSERT INTO agents.draft_runs (id,firm_id,matter_id,draft_id,started_by,status) VALUES ($1,$2,$3,$4,$5,'done')", run, w.firm, w.matter, draft, w.asha)
	w.sql("INSERT INTO agents.draft_sections (id,firm_id,matter_id,draft_id,position,heading,version,status) VALUES ($1,$2,$3,$4,1,'H',1,'written')", section, w.firm, w.matter, draft)
	w.sql("INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text,sources) VALUES ($1,$2,$3,$4,1,1,'sourced','The rent is due.',jsonb_build_array(jsonb_build_object('passageId',$5::text,'title','zanzibar.pdf','quote','zanzibar'))), ($6,$2,$3,$4,1,2,'template','Firm words.','[]')", uuid.New(), w.firm, w.matter, section, passage, uuid.New())
	w.sql("INSERT INTO agents.draft_edits (firm_id,matter_id,draft_id,action,made_by) VALUES ($1,$2,$3,'ready',$4)", w.firm, w.matter, draft, w.asha)
	w.sql("UPDATE agents.drafts SET ready_by=$1, ready_at=now()", w.asha)
	id, ids := w.deletion(&w.doc, "erasing"), []string{passage.String()}
	if n := w.erase(id, ids, true); n != 2 {
		t.Errorf("counted %d", n)
	}
	w.erase(id, ids, false)
	if n := w.number("SELECT count(*) FROM agents.draft_paragraphs b, agents.drafts d WHERE d.ready_at IS NULL AND (b.kind='template' OR b.kind='check' AND b.text='The rent is due.' AND b.sources::text LIKE '%Erased file%' AND b.sources::text NOT LIKE '%zanzibar%')"); n != 2 || w.erase(id, ids, true) != 0 {
		t.Errorf("%d paragraphs are as they should be", n)
	}
	w.sql("DELETE FROM core.deletions")
	whole := w.deletion(nil, "erasing")
	w.erase(whole, nil, false)
	if n := w.number("SELECT (SELECT count(*) FROM agents.drafts)+(SELECT count(*) FROM agents.draft_sections)+(SELECT count(*) FROM agents.draft_paragraphs)+(SELECT count(*) FROM agents.draft_runs)+(SELECT count(*) FROM agents.draft_edits)"); n != 0 {
		t.Errorf("%d rows of the matter are left", n)
	}
}

// A document keeps its words, but what rested on the erased file must be checked
// again, in every version, and the document is no longer ready.
func TestErasingAFileReopensTheDocumentsThatUsedIt(t *testing.T) {
	w := setup(t)
	passage := uuid.New()
	task := w.fill(w.matter, w.doc, passage)
	document := uuid.New()
	w.sql("INSERT INTO agents.written_documents (id,firm_id,matter_id,thread_id,task_id,title,made_by,open,version,ready_by,ready_at) VALUES ($1,$2,$3,$1,$4,'Letter',$5,0,2,$5,now())", document, w.firm, w.matter, task, w.asha)
	for number := 1; number <= 2; number++ {
		w.sql("INSERT INTO agents.written_versions (id,firm_id,matter_id,document_id,number,made_by,blocks) VALUES (gen_random_uuid(),$1,$2,$3,$4,$5,jsonb_build_array(jsonb_build_object('id',gen_random_uuid(),'kind','paragraph','state','sourced','note','','confirmed',false,'runs',jsonb_build_array(jsonb_build_object('text','The rent is due.')),'sources',jsonb_build_array(jsonb_build_object('passageId',$6::text,'title','zanzibar.pdf','quote','zanzibar'))), jsonb_build_object('id',gen_random_uuid(),'kind','paragraph','state','check','note','','confirmed',true,'runs',jsonb_build_array(jsonb_build_object('text','Dear Sir')),'sources','[]'::jsonb)))",
			w.firm, w.matter, document, number, w.asha, passage)
	}
	w.sql("INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) VALUES ($1,9,$2,$3,'w','written_document',jsonb_build_object('writtenDocument',jsonb_build_object('id',$4::text)))", task, w.firm, w.matter, document)
	id, ids := w.deletion(&w.doc, "erasing"), []string{passage.String()}
	if n := w.erase(id, ids, true); n != 5 { // both versions, and the task, date and fact beside them
		t.Errorf("counted %d", n)
	}
	w.erase(id, ids, false)
	if n := w.number("SELECT count(*) FROM agents.written_versions WHERE blocks::text NOT LIKE '%zanzibar%' AND blocks->0->>'state'='check' AND blocks->0->'runs'->0->>'text'='The rent is due.' AND blocks->1->>'confirmed'='true'"); n != 2 || w.erase(id, ids, true) != 0 {
		t.Errorf("%d versions are as they should be", n)
	}
	if w.number("SELECT count(*) FROM agents.written_documents WHERE ready_at IS NULL AND open=1") != 1 || w.number("SELECT count(*) FROM agents.events WHERE kind='written_document'") != 1 {
		t.Error("the document should be open again, and still be in its thread")
	}
	w.sql("DELETE FROM core.deletions")
	w.erase(w.deletion(nil, "erasing"), nil, false)
	if n := w.number("SELECT (SELECT count(*) FROM agents.written_documents)+(SELECT count(*) FROM agents.written_versions)"); n != 0 {
		t.Errorf("%d rows of the matter are left", n)
	}
}

func TestErasingAContractRemovesItsReview(t *testing.T) {
	w := setup(t)
	for _, doc := range []uuid.UUID{w.doc, uuid.New()} {
		review, rule := uuid.New(), uuid.New()
		w.sql("INSERT INTO agents.contract_reviews (id,firm_id,matter_id,file_id,file_name,pages,item_id,version_id,playbook,recipe_version,started_by) VALUES ($1,$2,$3,$4,'zanzibar.docx',1,$1,$1,'P',1,$5)", review, w.firm, w.matter, doc, w.asha)
		w.sql("INSERT INTO agents.contract_runs (id,firm_id,matter_id,review_id,started_by) VALUES ($1,$2,$3,$1,$4)", review, w.firm, w.matter, w.asha)
		w.sql("INSERT INTO agents.contract_rules (id,firm_id,matter_id,review_id,position,topic,want,fallback,never,clause,required,run_id) VALUES ($1,$2,$3,$4,1,'T','W','','','',false,$4)", rule, w.firm, w.matter, review)
		w.sql("INSERT INTO agents.contract_quotes (rule_id,number,firm_id,matter_id,review_id,quote,passage_id,page) VALUES ($1,1,$2,$3,$4,'zanzibar',$1,1)", rule, w.firm, w.matter, review)
		w.sql("INSERT INTO agents.contract_edits (id,firm_id,matter_id,review_id,rule_id,old_text,new_text,passage_id,page) VALUES ($1,$2,$3,$4,$1,'zanzibar','x',$1,1)", rule, w.firm, w.matter, review)
		w.sql("INSERT INTO agents.contract_decisions (firm_id,matter_id,review_id,rule_id,action,made_by) VALUES ($1,$2,$3,$4,'accepted',$5)", w.firm, w.matter, review, rule, w.asha)
	}
	left := func() int {
		return w.number("SELECT (SELECT count(*) FROM agents.contract_reviews)+(SELECT count(*) FROM agents.contract_runs)+(SELECT count(*) FROM agents.contract_rules)+(SELECT count(*) FROM agents.contract_quotes)+(SELECT count(*) FROM agents.contract_edits)+(SELECT count(*) FROM agents.contract_decisions)")
	}
	one := w.deletion(&w.doc, "erasing")
	if n := w.erase(one, nil, true); n != 1 {
		t.Errorf("counted %d", n)
	}
	w.erase(one, nil, false)
	if left() != 6 { // the other contract keeps its review
		t.Errorf("%d rows are left after one file", left())
	}
	w.sql("DELETE FROM core.deletions")
	w.erase(w.deletion(nil, "erasing"), nil, false)
	if left() != 0 {
		t.Errorf("%d rows are left after the matter", left())
	}
}

func TestErasingAFileMakesThePaperItAnsweredMissingAgain(t *testing.T) {
	w := setup(t)
	paper, kept, other := uuid.New(), uuid.New(), uuid.New()
	add := func(id, file uuid.UUID) {
		w.sql("INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by,review,reviewed_by,answered_by) VALUES ($1,$2,$3,'missing_paper','high','The reply.','[]','lawyer','accepted',$4,$5)", id, w.firm, w.matter, w.asha, file)
	}
	add(paper, w.doc)
	add(kept, other)
	id := w.deletion(&w.doc, "erasing")
	if left := w.erase(id, []string{}, true); left != 1 {
		t.Fatalf("before erasing, %d rows rest on the file, want 1", left)
	}
	w.erase(id, []string{}, false)
	if w.erase(id, []string{}, true) != 0 || w.number("SELECT count(*) FROM agents.problems WHERE id=$1 AND answered_by IS NULL", paper) != 1 || w.number("SELECT count(*) FROM agents.problems WHERE id=$1 AND answered_by=$2", kept, other) != 1 {
		t.Error("the erased file still answers a paper, or another file no longer does")
	}
}

// Erasing a file takes what it says of other papers and every relation on either
// side. What another file says of it stays, and looks for a file again.
func TestErasingAFileTakesItsRelations(t *testing.T) {
	w := setup(t)
	reply, third := uuid.New(), uuid.New()
	for _, f := range []uuid.UUID{w.doc, reply, third} {
		w.sql("INSERT INTO agents.relation_files (firm_id,file_id,matter_id,run_id) VALUES ($1,$2,$3,gen_random_uuid())", w.firm, f, w.matter)
		w.sql("INSERT INTO agents.mentions (firm_id,id,matter_id,file_id,passage_id,page,quote,kind,paper,picked,tried) VALUES ($1,gen_random_uuid(),$2,$3,gen_random_uuid(),1,'your notice','mentions','notice',$4,'x')", w.firm, w.matter, f, w.doc)
	}
	relate := func(from, to uuid.UUID) {
		w.sql("INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,in_file,passage_id,page,quote) VALUES ($1,gen_random_uuid(),$2,$3,$4,'replies_to','exact','run',$3,gen_random_uuid(),1,'your notice')", w.firm, w.matter, from, to)
	}
	relate(reply, w.doc)
	relate(w.doc, third)
	relate(reply, third)
	id := w.deletion(&w.doc, "erasing")
	if n := w.erase(id, nil, true); n != 6 { // three mentions, the file and two relations
		t.Errorf("counted %d", n)
	}
	w.erase(id, nil, false)
	if n := w.erase(id, nil, true); n != 0 {
		t.Errorf("%d are left", n)
	}
	if n := w.number("SELECT (SELECT count(*) FROM agents.relation_files)*100 + (SELECT count(*) FROM agents.mentions WHERE picked IS NULL AND tried='')*10 + (SELECT count(*) FROM agents.file_relations)"); n != 221 {
		t.Errorf("left: %d", n)
	}
	w.sql("DELETE FROM core.deletions")
	w.erase(w.deletion(nil, "erasing"), nil, false)
	if n := w.number("SELECT (SELECT count(*) FROM agents.relation_files) + (SELECT count(*) FROM agents.mentions) + (SELECT count(*) FROM agents.file_relations)"); n != 0 {
		t.Errorf("%d rows of the matter are left", n)
	}
}
