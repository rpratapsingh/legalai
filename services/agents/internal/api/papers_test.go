package api

import (
	"context"
	"crypto/ed25519"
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
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

func TestTheRequisitionList(t *testing.T) {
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
	firm, client, matter := uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	paper, risk := uuid.New(), uuid.New()
	sql(`INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by) VALUES
		($1,$3,$4,'missing_paper','high','Annexure B is mentioned.','[{"passageId":"p","title":"agreement.pdf","page":2,"quote":"as listed in Annexure B"}]','run'),
		($2,$3,$4,'risk','high','A penalty.','[{"passageId":"p","title":"agreement.pdf","page":2,"quote":"a penalty"}]','run')`, paper, risk, firm, matter)
	pub, key, _ := ed25519.GenerateKey(nil)
	here, away := uuid.NewString(), uuid.NewString() // away is not read, or in the trash
	srv := httptest.NewServer(New(Needs{DB: db, Core: briefCore{ready: []string{here}}, Decisions: decisions{}, Jobs: &log{}, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		token, _ := authz.Issue(key, firm, who, time.Now())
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
	base, mark := "/matters/"+matter.String(), "/papers/"+paper.String()
	is := func(state, missing string) {
		t.Helper()
		if got := call(viewer, 200, "GET", base+"/papers", ""); !strings.Contains(got, `"state":"`+state+`"`) || strings.Contains(got, "A penalty") {
			t.Errorf("want %s: %s", state, got)
		}
		if got := call(viewer, 200, "GET", base+"/brief", ""); !strings.Contains(got, `"missing":`+missing) {
			t.Errorf("%s: the dashboard should count %s: %s", state, missing, got)
		}
	}
	is("needed", "1")
	call(stranger, 404, "GET", base+"/papers", "")
	news := func(who uuid.UUID) bool {
		return strings.Contains(call(who, 200, "GET", "/waiting", ""), `"kind":"paper"`)
	}
	given := `{"state":"given","fileId":"` + here + `"}`
	for _, who := range []uuid.UUID{viewer, stranger} {
		call(who, 404, "PUT", mark, given)
	}
	call(owner, 404, "PUT", "/papers/"+risk.String(), given) // a risk is not a paper
	for _, bad := range []string{`{"state":"given"}`, `{"state":"needed","fileId":"` + here + `"}`, `{"state":"here"}`} {
		call(owner, 400, "PUT", mark, bad)
	}
	is("needed", "1")

	call(owner, 204, "PUT", mark, `{"state":"given","fileId":"`+away+`"}`)
	is("given", "1") // not read yet
	if news(viewer) {
		t.Error("a paper is news before it is read")
	}
	call(owner, 204, "PUT", mark, given)
	is("here", "0")
	if !news(viewer) || news(owner) || news(stranger) {
		t.Error("a paper that came in is news for the others on the matter only")
	}
	if got := call(owner, 200, "GET", base+"/problems", ""); strings.Count(got, `"answered":true`) != 1 {
		t.Errorf("the problems do not say that a file was given: %s", got)
	}
	call(owner, 204, "PUT", "/problems/"+paper.String()+"/review", `{"review":"open"}`) // undone under Findings
	is("needed", "1")
	call(owner, 204, "PUT", mark, `{"state":"not_needed"}`)
	is("not_needed", "0")
	call(owner, 204, "PUT", mark, `{"state":"needed"}`)

	id := uuid.NewString()
	add := `{"id":"` + id + `","title":" The board resolution ","priority":"low"}`
	call(viewer, 404, "POST", base+"/papers", add)
	call(stranger, 404, "POST", base+"/papers", add)
	call(owner, 400, "POST", base+"/papers", `{"id":"`+id+`","title":"  ","priority":"low"}`)
	call(owner, 400, "POST", base+"/papers", `{"id":"`+id+`","title":"x","priority":"urgent"}`)
	call(owner, 204, "POST", base+"/papers", add)
	call(owner, 204, "POST", base+"/papers", add) // once
	got := call(owner, 200, "GET", base+"/papers", "")
	if strings.Count(got, `"title":"The board resolution"`) != 1 || !strings.Contains(got, `"foundBy":"lawyer"`) || strings.Index(got, "Annexure") > strings.Index(got, "board") {
		t.Errorf("the list with a paper of the lawyer's: %s", got)
	}
}
