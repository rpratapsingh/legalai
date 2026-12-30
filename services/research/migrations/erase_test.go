package migrations_test

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/research/internal/threads"
	"legalai.local/legalai/services/research/migrations"
)

func TestErasingThreads(t *testing.T) {
	ctx := context.Background()
	admin, _ := testdb.NewWith(t, "app_research", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "research", Files: migrations.FS})
	db, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close(ctx)
	sql := func(q string, a ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	number := func(q string, a ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(ctx, q, a...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firm, asha, client, matter, other, file, passage := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'a@f.test')", asha, firm)
	for _, p := range []uuid.UUID{matter, other} {
		thread, question := uuid.New(), uuid.New()
		sql("INSERT INTO research.threads (id,firm_id,matter_id,title,created_by) VALUES ($1,$2,$3,'T',$4)", thread, firm, p, asha)
		sql("INSERT INTO research.questions (id,firm_id,matter_id,thread_id,asked_by,body,confirmed,look_in,sources_read) VALUES ($1,$2,$3,$4,$5,'Q',false,'both',jsonb_build_array(jsonb_build_object('kind','file','title','zanzibar.pdf','passageId',$6::text)))", question, firm, p, thread, asha, passage)
		sql(`INSERT INTO research.paragraphs (question_id,ordinal,firm_id,matter_id,body,sources) VALUES ($1,1,$2,$3,'The answer.',jsonb_build_array(jsonb_build_object('kind','file','title','zanzibar.pdf','passageId',$4::text),jsonb_build_object('kind','law','title','A v B','passageId','x')))`, question, firm, p, passage)
	}
	// A pin goes with its thread, and a thread without a matter goes with no matter.
	sql("INSERT INTO research.thread_pins (thread_id,firm_id,person_id) SELECT id, firm_id, $1 FROM research.threads", asha)
	private := uuid.New()
	sql("INSERT INTO research.threads (id,firm_id,title,created_by) VALUES ($1,$2,'T',$3)", private, firm, asha)
	sql("INSERT INTO research.questions (id,firm_id,thread_id,asked_by,body,confirmed,look_in) VALUES ($1,$2,$3,$4,'Q',false,'law')", uuid.New(), firm, private, asha)
	deletion := func(document *uuid.UUID) uuid.UUID {
		id := uuid.New()
		sql("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,file_id,matter,client,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,$5,'P','C','erasing',$6,$7,now())", id, firm, matter, client, document, asha, uuid.New())
		return id
	}
	// erase runs research's part of erasing, as the erasing job does.
	erase := func(deletion uuid.UUID, passages []string, countOnly bool) int {
		t.Helper()
		n, err := threads.Erase(ctx, db, deletion, passages, countOnly)
		if err != nil {
			t.Fatal(err)
		}
		return int(n)
	}
	one, ids := deletion(&file), []string{passage.String()}
	if a, b, c := erase(one, ids, true), erase(one, ids, false), erase(one, ids, true); a != 2 || b != 2 || c != 0 {
		t.Errorf("counted %d, changed %d, left %d", a, b, c)
	}
	if number("SELECT count(*) FROM research.paragraphs WHERE matter_id=$1 AND body='The answer.' AND sources->0->>'title'='Erased file' AND sources->1->>'title'='A v B'", matter) != 1 {
		t.Error("the answer should stay, with only the file's source marked as erased")
	}
	if number("SELECT count(*) FROM research.questions WHERE matter_id=$1 AND sources_read->0->>'title'='Erased file'", matter) != 1 {
		t.Error("what was read for the answer still names the file")
	}
	if number("SELECT count(*) FROM research.paragraphs WHERE matter_id=$1 AND sources->0->>'title'='zanzibar.pdf'", other) != 1 {
		t.Error("another matter was touched")
	}
	whole := deletion(nil)
	if a, b := erase(whole, []string{}, false), erase(whole, []string{}, true); a != 3 || b != 0 {
		t.Errorf("erased %d, left %d", a, b)
	}
	for table, left := range map[string]int{"threads": 2, "questions": 2, "paragraphs": 1, "thread_pins": 1} {
		if n := number("SELECT count(*) FROM research." + table); n != left {
			t.Errorf("%s holds %d rows", table, n)
		}
	}
	if number("SELECT count(*) FROM information_schema.columns WHERE table_schema='research' AND column_name='matter_id'") != 3 {
		t.Error("a new table of a matter must be added to threads.Erase")
	}
}
