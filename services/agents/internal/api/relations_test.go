package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

func TestRelatedFiles(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	sql := func(q string, a ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	firm, otherFirm, client, matter, second := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger, foreign, walled := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", firm, otherFirm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test'),($5,$6,'f@example.test'),($7,$4,'w@example.test')", owner, viewer, stranger, firm, foreign, otherFirm, walled)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','litigation'),($2,$3,$4,'Q','litigation')", matter, second, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer'),($1,$5,$3,'owner'),($1,$2,$6,'editor')", firm, matter, owner, viewer, second, walled)
	sql("INSERT INTO core.ethical_walls (firm_id,matter_id,person_id,created_by,reason) VALUES ($1,$2,$3,$4,'conflict')", firm, matter, walled, owner)
	lease, notice, reply, trashed, elsewhere := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	exact, unclear, hidden, far := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	relation := func(id, in, from, to uuid.UUID, kind, state string) {
		sql(`INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,in_file,passage_id,page,quote) VALUES ($1,$2,$3,$4,$5,$6,$7,'run',$4,$8,2,'We refer to your notice.')`, firm, id, in, from, to, kind, state, uuid.New())
	}
	relation(exact, matter, reply, notice, "replies_to", "exact")
	relation(unclear, matter, notice, lease, "mentions", "unclear")
	relation(hidden, matter, reply, trashed, "mentions", "exact")
	relation(far, second, elsewhere, uuid.New(), "mentions", "exact")
	sql(`INSERT INTO agents.relation_files (firm_id,file_id,matter_id,run_id,status,paper,day,parties) VALUES ($1,$2,$3,$4,'done','notice','2024-03-05','{}')`, firm, notice, matter, uuid.New())
	recipe, err := recipes.LoadRelations()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Core: briefCore{ready: []string{lease.String(), notice.String(), reply.String()}}, Decisions: decisions{}, Jobs: jobs, Relations: recipe, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		of := firm
		if who == foreign {
			of = otherFirm
		}
		token, _ := authz.Issue(key, of, who, time.Now())
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Errorf("%s %s answered %d, want %d: %s", method, path, res.StatusCode, want, b)
		}
		return string(b)
	}
	base := "/matters/" + matter.String()
	states := func(query string) map[uuid.UUID]string {
		t.Helper()
		var out FileRelationList
		if err := json.Unmarshal([]byte(call(viewer, 200, "GET", base+"/file-relations"+query, "")), &out); err != nil {
			t.Fatal(err)
		}
		all := map[uuid.UUID]string{}
		for _, x := range out.Relations {
			all[x.Id] = string(x.Kind) + " " + string(x.State) + " " + string(x.FoundBy)
		}
		return all
	}
	is := func(id uuid.UUID, want string) {
		t.Helper()
		if got := states("")[id]; got != want {
			t.Errorf("the relation is %q, want %q", got, want)
		}
	}

	// Who sees what. A file in the trash, and another matter, are left out.
	if got := states(""); len(got) != 2 || got[exact] == "" || got[unclear] == "" {
		t.Errorf("the matter shows %v", got)
	}
	if got := states("?fileId=" + lease.String()); len(got) != 1 || got[unclear] == "" {
		t.Errorf("the lease shows %v", got)
	}
	add := func(id, from, to uuid.UUID, kind string) string {
		return `{"id":"` + id.String() + `","fromFile":"` + from.String() + `","toFile":"` + to.String() + `","kind":"` + kind + `"}`
	}
	run, item := uuid.New(), "/file-relations/"+exact.String()
	start := `{"id":"` + run.String() + `"}`
	for _, who := range []uuid.UUID{stranger, foreign, walled} {
		call(who, 404, "GET", base+"/file-relations", "")
	}
	for _, who := range []uuid.UUID{viewer, stranger, foreign, walled} {
		call(who, 404, "PUT", item, `{"state":"dismissed"}`)
		call(who, 404, "POST", base+"/file-relations", add(uuid.New(), lease, reply, "mentions"))
		call(who, 404, "POST", base+"/relation-runs", start)
		call(who, 404, "POST", "/relation-runs/"+run.String()+"/stop", "")
	}
	is(exact, "replies_to exact run")
	if len(jobs.lines) != 0 {
		t.Fatal("work began for someone who may not edit")
	}

	// A lawyer decides, and takes it back. What was exact then waits to be checked.
	call(owner, 400, "PUT", item, `{"state":"exact"}`)
	call(owner, 204, "PUT", item, `{"state":"dismissed"}`)
	is(exact, "replies_to dismissed run")
	call(owner, 204, "PUT", item, `{"state":"open"}`)
	is(exact, "replies_to unclear run")
	call(owner, 204, "PUT", item, `{"state":"confirmed"}`)
	is(exact, "replies_to confirmed run")

	// Adding. Files of another matter, in the trash or unknown are not found.
	mine := uuid.New()
	for _, f := range []uuid.UUID{elsewhere, trashed, uuid.New()} {
		call(owner, 404, "POST", base+"/file-relations", add(mine, notice, f, "changes"))
	}
	call(owner, 400, "POST", base+"/file-relations", add(mine, notice, notice, "changes"))
	call(owner, 400, "POST", base+"/file-relations", add(mine, notice, lease, "likes"))
	call(owner, 400, "POST", base+"/file-relations", add(mine, notice, reply, "mentions")) // these two are confirmed as a reply
	for range 2 {
		call(owner, 204, "POST", base+"/file-relations", add(mine, notice, lease, "made_under"))
	}
	if got := states(""); len(got) != 2 || got[mine] != "made_under confirmed lawyer" { // the unclear one made way
		t.Errorf("after adding: %v", got)
	}
	call(owner, 400, "PUT", "/file-relations/"+mine.String(), `{"state":"open"}`)
	call(owner, 204, "PUT", "/file-relations/"+mine.String(), `{"state":"dismissed"}`)
	again := uuid.New()
	call(owner, 204, "POST", base+"/file-relations", add(again, notice, lease, "mentions"))
	call(owner, 400, "PUT", "/file-relations/"+mine.String(), `{"state":"confirmed"}`) // two files have one relation that counts
	is(mine, "made_under dismissed lawyer")
	is(again, "mentions confirmed lawyer")

	// Starting a run.
	call(owner, 400, "POST", base+"/relation-runs", `{"id":"`+uuid.Nil.String()+`"}`)
	call(owner, 202, "POST", base+"/relation-runs", start)
	call(owner, 202, "POST", base+"/relation-runs", start)
	call(owner, 400, "POST", base+"/relation-runs", `{"id":"`+uuid.NewString()+`"}`) // one at a time
	sql("INSERT INTO agents.relation_files (firm_id,file_id,matter_id,run_id,status) VALUES ($1,$2,$3,$4,'failed')", firm, lease, matter, run)
	if got := call(viewer, 200, "GET", base+"/file-relations", ""); !strings.Contains(got, `"status":"working"`) || !strings.Contains(got, `"notRead":["`+lease.String()+`"]`) {
		t.Errorf("the run shows as %s", got)
	}
	call(owner, 202, "POST", "/relation-runs/"+run.String()+"/stop", "")
	if got := strings.Join(jobs.lines, ","); got != "relations,relations,stop relations" {
		t.Errorf("the job was told %q", got)
	}

	// The requisition list suggests a file, and the lawyer decides.
	paper := uuid.New()
	sql(`INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by) VALUES ($1,$2,$3,'missing_paper','high','Notice dated 5 March 2024',$4,'run')`, paper, firm, matter,
		`[{"passageId":"`+uuid.NewString()+`","fileId":"`+lease.String()+`","title":"lease.pdf","page":2,"quote":"the notice dated 5 March 2024"}]`)
	if got := call(viewer, 200, "GET", base+"/papers", ""); !strings.Contains(got, `"mayBe":["`+notice.String()+`"]`) || !strings.Contains(got, `"state":"needed"`) {
		t.Errorf("no file is suggested: %s", got)
	}
	call(owner, 204, "PUT", "/papers/"+paper.String(), `{"state":"not_needed"}`)
	if got := call(viewer, 200, "GET", base+"/papers", ""); !strings.Contains(got, `"mayBe":[]`) {
		t.Errorf("a file is still suggested: %s", got)
	}
}
