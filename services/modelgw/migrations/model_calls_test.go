package migrations_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/modelgw/internal/modelcalls"
	"legalai.local/legalai/services/modelgw/migrations"
)

type world struct {
	t                                                  *testing.T
	admin, app                                         *pgx.Conn
	firm, other, owner, editor, viewer, boss, stranger uuid.UUID
	matter, elsewhere, client                          uuid.UUID
}

func setup(t *testing.T) *world {
	t.Helper()
	ctx := context.Background()
	a, b := testdb.NewWith(t, "app_modelgw", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "modelgw", Files: migrations.FS})
	w := &world{t: t, firm: uuid.New(), other: uuid.New(), owner: uuid.New(), editor: uuid.New(), viewer: uuid.New(), boss: uuid.New(), stranger: uuid.New(), matter: uuid.New(), elsewhere: uuid.New(), client: uuid.New()}
	var err error
	if w.admin, err = pgx.Connect(ctx, a); err != nil {
		t.Fatal(err)
	}
	if w.app, err = pgx.Connect(ctx, b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.admin.Close(ctx); w.app.Close(ctx) })
	w.sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", w.firm, w.other)
	for i, p := range []uuid.UUID{w.owner, w.editor, w.viewer, w.boss} {
		w.sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$2,$3,$4)", p, w.firm, p.String()+"@f.test", i == 3)
	}
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'s@g.test')", w.stranger, w.other)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", w.client, w.firm, w.owner)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','contract'),($2,$3,$4,'O','contract')", w.matter, w.elsewhere, w.firm, w.client)
	for p, role := range map[uuid.UUID]string{w.owner: "owner", w.editor: "editor", w.viewer: "viewer"} {
		w.sql("INSERT INTO core.matter_access (firm_id,person_id,matter_id,role) VALUES ($1,$2,$3,$4)", w.firm, p, w.matter, role)
	}
	return w
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}

// erase runs the gateway's part of erasing, as the erasing job does.
func (w *world) erase(deletion uuid.UUID, passages []string, countOnly bool) int {
	w.t.Helper()
	n, err := modelcalls.EraseCalls(context.Background(), w.admin, deletion, passages, countOnly)
	if err != nil {
		w.t.Fatal(err)
	}
	return int(n)
}

func (w *world) number(q string, a ...any) (n int) {
	w.t.Helper()
	if err := w.admin.QueryRow(context.Background(), q, a...).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

// record writes a call the way the gateway does, as app_modelgw.
func (w *world) record(matter uuid.UUID, passage string, reply string) uuid.UUID {
	w.t.Helper()
	id, ctx := uuid.New(), context.Background()
	sources := `[{"id":"S1","text":"` + reply + `","passageId":"` + passage + `"},{"id":"S2","text":"A judgment of the court."}]`
	if err := modelcalls.Begin(ctx, w.app, modelcalls.Record{ID: id, Firm: w.firm, Matter: matter, Person: w.owner, Kind: "generate", Work: "question:" + uuid.NewString(),
		Job: "research_answer", Provider: "ollama", Model: "qwen3:1.7b", Settings: []byte("{}"), Instructions: "Answer from the sources.", Tools: []byte("[]"),
		Turns: []byte(`[{"role":"user","text":"What stopped?"}]`), Sources: []byte(sources), Passages: []string{passage}, PromptSHA: "abc"}); err != nil {
		w.t.Fatal(err)
	}
	if err := modelcalls.End(ctx, w.app, id, modelcalls.Result{Reply: reply, Calls: []byte("[]"), Input: 10, Output: 5, Ms: 120, Attempts: 1, Outcome: "ok"}); err != nil {
		w.t.Fatal(err)
	}
	return id
}

// as reads with one person's identity, as firmdb does.
func (w *world) as(firm, person uuid.UUID, q string, a ...any) (n int) {
	w.t.Helper()
	ctx := context.Background()
	err := pgx.BeginFunc(ctx, w.app, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT set_config('app.firm_id',$1,true), set_config('app.person_id',$2,true)`, firm.String(), person.String()); err != nil {
			return err
		}
		return tx.QueryRow(ctx, q, a...).Scan(&n)
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return n
}

func TestOnlyOwnersAndEditorsReadARecord(t *testing.T) {
	w := setup(t)
	w.record(w.matter, "p1", "It stopped.")
	for who, want := range map[uuid.UUID]int{w.owner: 1, w.editor: 1, w.viewer: 0, w.boss: 0} {
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_calls") + w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_call_sources")/2; got != 2*want {
			t.Errorf("%v sees %d", who, got)
		}
	}
	if n := w.as(w.other, w.stranger, "SELECT count(*) FROM modelgw.model_calls"); n != 0 {
		t.Error("another firm sees a record")
	}
}

// The calls that wrote a document hold its words, so only its author reads them.
func TestOnlyItsAuthorReadsTheRecordOfADocument(t *testing.T) {
	w := setup(t)
	id := w.record(w.matter, "p1", "Dear Sir.")
	w.sql("UPDATE modelgw.model_calls SET work='task:'||gen_random_uuid()||'/written', person_id=$2 WHERE id=$1", id, w.editor)
	for who, want := range map[uuid.UUID]int{w.owner: 0, w.editor: 1, w.viewer: 0, w.boss: 0} {
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_calls"); got != want {
			t.Errorf("%v sees %d calls", who, got)
		}
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_call_sources"); got != 2*want {
			t.Errorf("%v sees %d sources", who, got)
		}
	}
}

func TestARecordCannotBeChanged(t *testing.T) {
	w := setup(t)
	id := w.record(w.matter, "p1", "It stopped.")
	ctx := context.Background()
	for _, q := range []string{"UPDATE modelgw.model_calls SET reply='Something else'", "DELETE FROM modelgw.model_calls", "INSERT INTO modelgw.model_call_sources (call_id,ordinal,firm_id,matter_id,label,text) SELECT id,9,firm_id,matter_id,'S9','x' FROM modelgw.model_calls"} {
		if _, err := w.app.Exec(ctx, q); err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: %v", q, err)
		}
	}
	if err := modelcalls.End(ctx, w.app, id, modelcalls.Result{Reply: "Something else", Calls: []byte("[]"), Input: 1, Output: 1, Ms: 1, Attempts: 1, Outcome: "ok"}); err != nil {
		t.Fatal(err)
	}
	// As the recorder, too: a finished record and its sources stay as they are.
	for name, q := range map[string]string{
		"rewrite what was asked":  "UPDATE modelgw.model_calls SET instructions = 'x'",
		"read what was asked":     "SELECT instructions FROM modelgw.model_calls",
		"add a source afterwards": "INSERT INTO modelgw.model_call_sources (call_id,ordinal,firm_id,matter_id,label,text) SELECT id,9,'" + w.firm.String() + "','" + w.matter.String() + "','S9','x' FROM modelgw.model_calls",
		"delete a record":         "DELETE FROM modelgw.model_calls",
	} {
		err := pgx.BeginFunc(ctx, w.app, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, "SET LOCAL ROLE modelgw_record"); err != nil {
				return err
			}
			_, err := tx.Exec(ctx, q)
			return err
		})
		if err == nil {
			t.Errorf("the recorder could %s", name)
		}
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls WHERE reply='It stopped.' AND outcome='ok'") != 1 {
		t.Error("a finished call was written again")
	}
}

func (w *world) deletion(document *uuid.UUID) uuid.UUID {
	return w.deletionOf(w.matter, document, "erasing")
}

func (w *world) deletionOf(matter uuid.UUID, document *uuid.UUID, state string) uuid.UUID {
	id := uuid.New()
	w.sql("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,file_id,matter,client,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,$5,'P','C',$6,$7,$8,now())",
		id, w.firm, matter, w.client, document, state, w.owner, uuid.New())
	return id
}

func TestErasingAFileTakesItsWordsOutOfEveryCall(t *testing.T) {
	w := setup(t)
	read := w.record(w.matter, "p1", "The loom zanzibar stopped.")
	other := w.record(w.matter, "p2", "Another file.")
	there := w.record(w.elsewhere, "p1", "The loom zanzibar stopped.")
	doc := uuid.New()
	id := w.deletion(&doc)
	erase := func(count bool) int { return w.erase(id, []string{"p1"}, count) }
	if a, b, c := erase(true), erase(false), erase(true); a != 1 || b != 1 || c != 0 {
		t.Errorf("counted %d, erased %d, left %d", a, b, c)
	}
	if w.number("SELECT count(*) FROM modelgw.model_call_sources s JOIN modelgw.model_calls c ON c.id=s.call_id WHERE c.matter_id=$1 AND (s.text LIKE '%zanzibar%' OR c.reply LIKE '%zanzibar%')", w.matter)+
		w.number("SELECT count(*) FROM modelgw.model_calls WHERE id=$1 AND turns::text LIKE '%stopped%'", read) != 0 {
		t.Error("the file's words are still in a record")
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls WHERE id=$1 AND erased AND instructions <> '' AND job='research_answer'", read) != 1 {
		t.Error("the call itself should stay, marked as erased")
	}
	if w.number("SELECT count(*) FROM modelgw.model_call_sources WHERE call_id=$1 AND label='S2' AND text <> ''", read) != 1 {
		t.Error("the judgment beside it should stay")
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls WHERE id IN ($1,$2) AND NOT erased AND reply <> ''", other, there) != 2 {
		t.Error("a call that did not read the file, or another matter, was touched")
	}
}

func TestErasingAMatterTakesEveryCall(t *testing.T) {
	w := setup(t)
	w.record(w.matter, "p1", "a")
	w.record(w.matter, "p2", "b")
	w.record(w.elsewhere, "p3", "c")
	id := w.deletion(nil)
	if n := w.erase(id, nil, false); n != 2 {
		t.Errorf("erased %d", n)
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls")+w.number("SELECT count(*) FROM modelgw.model_call_sources") != 1+2 {
		t.Error("the matter's calls or another matter's were wrong")
	}
	if w.erase(w.deletionOf(w.elsewhere, nil, "trash"), nil, false) != 0 {
		t.Error("erased without core's leave")
	}
}

// A new table with a matter_id that erasing does not name would survive the
// deletion of its matter.
func TestEveryTableOfAMatterIsErased(t *testing.T) {
	w := setup(t)
	rows, err := w.admin.Query(context.Background(), "SELECT table_name FROM information_schema.columns WHERE table_schema='modelgw' AND column_name='matter_id'")
	if err != nil {
		t.Fatal(err)
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(names) != 2 {
		t.Fatalf("found %v, %v", names, err)
	}
	for _, n := range names {
		if !slices.Contains(modelcalls.Tables, n) {
			t.Errorf("modelgw.%s is not erased with its matter: add it to modelcalls.Tables", n)
		}
	}
}

// A call that read two matters is open only to someone who can open both, and goes with either.
func TestACallThatReadTwoMattersNeedsBoth(t *testing.T) {
	w := setup(t)
	both := func(passage string) uuid.UUID {
		id := w.record(w.matter, passage, "The loom zanzibar stopped.")
		w.sql("UPDATE modelgw.model_calls SET second_matter_id=$2 WHERE id=$1", id, w.elsewhere)
		return id
	}
	id := both("p1")
	w.record(w.matter, "p3", "Of the first matter alone.")
	w.sql("INSERT INTO core.matter_access (firm_id,person_id,matter_id,role) VALUES ($1,$2,$3,'viewer')", w.firm, w.editor, w.elsewhere)
	for who, want := range map[uuid.UUID]int{w.owner: 1, w.editor: 2, w.viewer: 0, w.boss: 0} {
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_calls"); got != want {
			t.Errorf("%v sees %d calls", who, got)
		}
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.model_call_sources"); got != 2*want {
			t.Errorf("%v sees %d sources", who, got)
		}
	}
	// A file of the second matter is erased: its words leave the call as well.
	doc := uuid.New()
	if n := w.erase(w.deletionOf(w.elsewhere, &doc, "erasing"), []string{"p1"}, false); n != 1 {
		t.Errorf("erased a file from %d calls", n)
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls c JOIN modelgw.model_call_sources s ON s.call_id=c.id WHERE c.id=$1 AND (c.reply<>'' OR s.passage_id='p1' AND s.text<>'')", id) != 0 {
		t.Error("the erased file's words are still in the call")
	}
	both("p2")
	if n := w.erase(w.deletionOf(w.elsewhere, nil, "erasing"), nil, false); n != 2 {
		t.Errorf("erasing the second matter took %d calls", n)
	}
	if w.number("SELECT count(*) FROM modelgw.model_calls") != 1 {
		t.Error("the call of the first matter alone should stay")
	}
}
