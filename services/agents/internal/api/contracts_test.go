package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// copier stands in for core when a copy is made.
type copier struct {
	core   shelf
	asked  *corepb.CopyWithChangesRequest
	refuse bool
	corepb.MatterServiceClient
}

func (c *copier) RecordExport(ctx context.Context, in *corepb.RecordExportRequest, o ...grpc.CallOption) (*corepb.RecordExportResponse, error) {
	return c.core.RecordExport(ctx, in, o...)
}
func (c *copier) StartWork(ctx context.Context, in *corepb.StartWorkRequest, o ...grpc.CallOption) (*corepb.StartWorkResponse, error) {
	return c.core.StartWork(ctx, in, o...)
}
func (c *copier) FindChanges(_ context.Context, in *corepb.FindChangesRequest, _ ...grpc.CallOption) (*corepb.FindChangesResponse, error) {
	out := &corepb.FindChangesResponse{Outcome: "found"}
	for _, x := range in.Changes {
		at := &corepb.ChangePlace{Paragraph: "A clause with " + x.Old, Old: x.Old}
		if x.Old == "" {
			at.Reason = "not_possible"
		}
		out.Places = append(out.Places, at)
	}
	return out, nil
}
func (c *copier) CopyWithChanges(_ context.Context, in *corepb.CopyWithChangesRequest, _ ...grpc.CallOption) (*corepb.CopyWithChangesResponse, error) {
	c.asked = in
	if c.refuse {
		return &corepb.CopyWithChangesResponse{Outcome: "nothing", Refused: []*corepb.RefusedChange{{Change: 0, Reason: "repeated"}}}, nil
	}
	return &corepb.CopyWithChangesResponse{Outcome: "made", Name: "supply (edits).docx"}, nil
}

func TestWhoCanReviewAContract(t *testing.T) {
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
	number := func(q string, a ...any) (n int) {
		t.Helper()
		if err := admin.QueryRow(ctx, q, a...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firm, other, client, matter, review := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger, abroad := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", firm, other)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test'),($5,$6,'n@north.test')", owner, viewer, stranger, firm, abroad, other)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	recipe, err := recipes.LoadContract()
	if err != nil {
		t.Fatal(err)
	}
	notice, playbook := uuid.New(), uuid.New()
	shelfOf := books{items: map[string]*corepb.ReadApprovedResponse{
		notice.String():   {Item: &corepb.LibraryItem{Id: notice.String(), VersionId: uuid.NewString(), Kind: "template", Title: "Notice"}, Sections: []*corepb.LibrarySection{{Heading: "H", Text: "T"}}},
		playbook.String(): {Item: &corepb.LibraryItem{Id: playbook.String(), VersionId: uuid.NewString(), Kind: "playbook", Title: "Buyer"}, Rules: []*corepb.LibraryRule{{Topic: "Liability", Position: "No cap"}, {Topic: "Disputes", Position: "India", Clause: "One arbitrator.", Required: true}, {Topic: "Insurance", Position: "Insured"}}},
	}}
	files := []*corepb.ReadyFile{{Id: uuid.NewString(), Name: "supply.docx", Pages: 4, UnreadPages: []int32{2}}, {Id: uuid.NewString(), Name: "other.pdf", Pages: 1}}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs, written := &log{}, &exports{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Core: shelf{files: files, log: written}, Threads: threads{}, Law: law{}, Library: shelfOf, Jobs: jobs, Contract: recipe, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		of := firm
		if who == abroad {
			of = other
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
	base, one := "/matters/"+matter.String()+"/contract-reviews", "/contract-reviews/"+review.String()
	new := func(file string, book uuid.UUID) string {
		return fmt.Sprintf(`{"id":%q,"fileId":%q,"playbookId":%q}`, review, file, book)
	}
	look := func() (c ContractReview) {
		t.Helper()
		if err := json.Unmarshal([]byte(call(viewer, 200, "GET", one, "")), &c); err != nil {
			t.Fatal(err)
		}
		return c
	}
	good := new(files[0].Id, playbook)
	for _, who := range []uuid.UUID{viewer, stranger, abroad} {
		call(who, 404, "POST", base, good)
	}
	call(owner, 400, "POST", base, new(files[0].Id, notice))
	call(owner, 404, "POST", base, new(files[0].Id, uuid.New())) // not approved, or retired
	call(owner, 404, "POST", base, new(uuid.NewString(), playbook))
	if number("SELECT count(*) FROM agents.contract_reviews") != 0 || len(jobs.lines) != 0 {
		t.Fatal("a review began")
	}
	call(owner, 202, "POST", base, good)
	call(owner, 202, "POST", base, good)
	c := look()
	if len(c.Rules) != 3 || c.Unread != "2" || !c.Working || c.Open != 0 || c.Rules[1].Clause != "One arbitrator." {
		t.Fatalf("the review: %+v", c)
	}
	liability, disputes, insurance := c.Rules[0].Id, c.Rules[1].Id, c.Rules[2].Id
	rule := func(id uuid.UUID) string { return "/contract-rules/" + id.String() }
	call(owner, 400, "PUT", rule(liability), `{"settled":true}`)                 // it is being read
	call(owner, 404, "PUT", rule(liability)+"/edit", `{"action":"accepted"}`)    // there is no edit
	call(owner, 400, "POST", one+"/again", fmt.Sprintf(`{"id":%q}`, uuid.New())) // nothing failed

	// What the engine would have written.
	place := uuid.New()
	sql("UPDATE agents.contract_runs SET status='done'")
	sql("UPDATE agents.contract_rules SET status=CASE id WHEN $1 THEN 'differs' ELSE 'missing' END", liability)
	sql("INSERT INTO agents.contract_quotes (rule_id,number,firm_id,matter_id,review_id,quote,passage_id,page,decides) VALUES ($1,0,$2,$3,$4,'capped at Rs. 5,000',$5,3,true)", liability, firm, matter, review, place)
	sql("INSERT INTO agents.contract_edits (id,firm_id,matter_id,review_id,rule_id,old_text,new_text,passage_id,page) VALUES (gen_random_uuid(),$1,$2,$3,$4,'Rs. 5,000','Rs. 9,000',$6,3),(gen_random_uuid(),$1,$2,$3,$5,'','One arbitrator.',NULL,NULL)", firm, matter, review, liability, disputes, place)
	if c = look(); c.Open != 2 || c.Rules[2].NeedsYou || !c.Rules[1].Edit.FromPlaybook || c.Rules[0].Edit.FromPlaybook || c.Rules[0].Places[0].Page != 3 {
		t.Errorf("open %d: %+v", c.Open, c.Rules) // insurance is only nice to have
	}
	accept, before := `{"action":"accepted"}`, len(jobs.lines)
	for _, who := range []uuid.UUID{viewer, stranger, abroad} {
		call(who, 404, "PUT", rule(liability)+"/edit", accept)
		call(who, 404, "PUT", rule(insurance), `{"settled":true}`)
		call(who, 404, "POST", one+"/stop", "")
		call(who, 404, "POST", one+"/again", fmt.Sprintf(`{"id":%q}`, uuid.New()))
	}
	for _, path := range []string{base, one, one + "/export?as=word"} {
		call(stranger, 404, "GET", path, "")
		call(abroad, 404, "GET", path, "")
	}
	if len(jobs.lines) != before || len(written.lines) != 0 {
		t.Errorf("something happened for someone who may not: %v %v", jobs.lines, written.lines)
	}
	call(owner, 400, "PUT", rule(liability)+"/edit", `{"action":"changed"}`)
	call(owner, 400, "PUT", rule(liability)+"/edit", `{"action":"changed","text":"Rs. 5,000"}`) // that changes nothing
	call(owner, 400, "PUT", rule(liability)+"/edit", `{"action":"changed","text":"[[a sum]]"}`)
	call(owner, 204, "PUT", rule(liability)+"/edit", `{"action":"changed","text":"Rs. 12,000"}`)
	call(owner, 204, "PUT", rule(disputes)+"/edit", `{"action":"rejected"}`)
	if c = look(); c.Open != 0 || *c.Rules[0].Edit.Own != "Rs. 12,000" || c.Rules[0].Edit.New != "Rs. 9,000" || c.Rules[1].Edit.Decision != "rejected" || len(c.Rules[0].Decisions) != 1 {
		t.Errorf("after the decisions: %+v", c.Rules)
	}
	r := contractReport(c)
	if len(r.Grids) != 2 || len(r.Grids[1].Rows) != 1 || r.Grids[1].Rows[0][3].Text != "Rs. 12,000" || !strings.Contains(strings.Join(r.Notes, " "), "could not be read: 2") {
		t.Errorf("the report: %+v", r)
	}
	copies := &copier{core: shelf{files: files, log: written}}
	srv.Config.Handler = New(Needs{DB: db, Decisions: decisions{}, Core: copies, Threads: threads{}, Law: law{}, Library: shelfOf, Jobs: jobs, Contract: recipe, Key: pub})
	fresh := fmt.Sprintf(`{"id":%q}`, uuid.New())
	for _, who := range []uuid.UUID{stranger, abroad} {
		call(who, 404, "GET", one+"/word", "")
		call(who, 404, "POST", one+"/word", "")
	}
	if got := call(viewer, 200, "GET", one+"/word", ""); strings.Count(got, `"ruleId"`) != 1 || !strings.Contains(got, `"new":"Rs. 12,000"`) || !strings.Contains(got, `"paragraph":"A clause with Rs. 5,000"`) || !strings.Contains(got, `"canEdit":false`) {
		t.Errorf("for Word: %s", got) // the rejected edit stays out
	}
	call(viewer, 204, "POST", one+"/word", "")
	if fmt.Sprint(written.lines) != "[contract addin]" {
		t.Errorf("the log: %v", written.lines)
	}
	written.lines = nil
	for _, who := range []uuid.UUID{viewer, stranger, abroad} {
		call(who, 404, "POST", one+"/copy", fresh)
	}
	if copies.asked != nil {
		t.Fatal("a copy was made for someone who may not")
	}
	if got := call(owner, 200, "POST", one+"/copy", fresh); !strings.Contains(got, `"made":1`) || len(copies.asked.Changes) != 1 || copies.asked.Changes[0].New != "Rs. 12,000" || copies.asked.Changes[0].Comment != "" || copies.asked.FileId != files[0].Id {
		t.Errorf("the copy: %s, from %v", got, copies.asked) // the rejected edit stays out, and so do the reasons
	}
	copies.refuse = true
	if got := call(owner, 200, "POST", one+"/copy", strings.Replace(fresh, "}", `,"comments":true}`, 1)); !strings.Contains(got, `"topic":"Liability"`) || !strings.Contains(got, `"made":0`) || !strings.HasPrefix(copies.asked.Changes[0].Comment, "Liability") {
		t.Errorf("a refused edit: %s, from %v", got, copies.asked)
	}
	copies.asked = nil
	call(owner, 204, "PUT", rule(liability)+"/edit", `{"action":"reopened"}`)
	if got := call(owner, 200, "POST", one+"/copy", fresh); !strings.Contains(got, `"nothing"`) || copies.asked != nil {
		t.Errorf("without accepted edits: %s", got)
	}
	if c = look(); c.Open != 1 || c.Rules[0].Edit.Own != nil {
		t.Errorf("after taking it back: %+v", c.Rules[0].Edit)
	}
	for range 2 { // twice is the same as once
		call(owner, 204, "PUT", rule(liability), `{"settled":true}`)
	}
	if c = look(); c.Open != 0 || len(c.Rules[0].Decisions) != 3 {
		t.Errorf("a settled rule: %+v", c.Rules[0])
	}
	call(owner, 204, "PUT", rule(liability), `{"settled":false}`)
	for _, as := range []string{"word", "excel"} {
		call(viewer, 200, "GET", one+"/export?as="+as, "")
	}
	if fmt.Sprint(written.lines) != "[contract word contract excel]" {
		t.Errorf("the log of exports: %v", written.lines)
	}
	written.down = true
	call(owner, 500, "GET", one+"/export?as=word", "") // no log, no file

	sql("UPDATE agents.contract_rules SET status='failed' WHERE id=$1", insurance)
	again := fmt.Sprintf(`{"id":%q}`, uuid.New())
	call(owner, 202, "POST", one+"/again", again)
	call(owner, 202, "POST", one+"/again", again)
	call(owner, 202, "POST", one+"/stop", "")
	if n := number("SELECT count(*) FROM agents.contract_rules WHERE status='queued'"); n != 1 || jobs.lines[len(jobs.lines)-1] != "stop contract" {
		t.Errorf("%d rules wait, jobs %v", n, jobs.lines)
	}
}
