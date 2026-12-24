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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// books stands in for the firm's library.
type books struct {
	corepb.LibraryServiceClient
	items map[string]*corepb.ReadApprovedResponse
}

func (b books) ReadApproved(_ context.Context, in *corepb.ReadApprovedRequest, _ ...grpc.CallOption) (*corepb.ReadApprovedResponse, error) {
	if x := b.items[in.Id]; x != nil {
		return x, nil
	}
	return nil, status.Error(codes.NotFound, "not found")
}

func TestWhoCanDraft(t *testing.T) {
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
	firm, other, client, matter, draft := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger, abroad := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", firm, other)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test'),($5,$6,'n@north.test')", owner, viewer, stranger, firm, abroad, other)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	recipe, err := recipes.LoadDraft()
	if err != nil {
		t.Fatal(err)
	}
	notice, playbook := uuid.New(), uuid.New()
	shelfOf := books{items: map[string]*corepb.ReadApprovedResponse{
		notice.String():   {Item: &corepb.LibraryItem{Id: notice.String(), VersionId: uuid.NewString(), Kind: "template", Title: "Notice"}, Sections: []*corepb.LibrarySection{{Heading: "Lease", Text: "The rent is [[rent]]."}, {Heading: "Demand", Text: "Pay."}}},
		playbook.String(): {Item: &corepb.LibraryItem{Id: playbook.String(), VersionId: uuid.NewString(), Kind: "playbook", Title: "Rules"}},
	}}
	files := []*corepb.ReadyFile{{Id: uuid.NewString(), Name: "lease.pdf", Pages: 4}}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Core: shelf{files: files, log: &exports{}}, Threads: threads{}, Law: law{}, Library: shelfOf, Jobs: jobs, Draft: recipe, Key: pub}))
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
	base, one := "/matters/"+matter.String()+"/drafts", "/drafts/"+draft.String()
	new := func(title string, template uuid.UUID, more string) string {
		return fmt.Sprintf(`{"id":%q,"title":%q,"templateId":%q%s}`, draft, title, template, more)
	}
	look := func() (d Draft) {
		t.Helper()
		if err := json.Unmarshal([]byte(call(viewer, 200, "GET", one, "")), &d); err != nil {
			t.Fatal(err)
		}
		return d
	}
	good := new("Rent notice", notice, fmt.Sprintf(`,"fileIds":[%q]`, files[0].Id))
	for _, who := range []uuid.UUID{viewer, stranger, abroad} {
		call(who, 404, "POST", base, good)
		call(who, 404, "POST", base, new(" ", notice, "")) // hidden comes before wrong
	}
	call(owner, 400, "POST", base, new(" ", notice, ""))
	call(owner, 400, "POST", base, new("two\nlines", notice, ""))
	call(owner, 400, "POST", base, new("A playbook", playbook, ""))
	call(owner, 404, "POST", base, new("Not approved, or retired", uuid.New(), ""))
	call(owner, 404, "POST", base, new("A file of another matter", notice, fmt.Sprintf(`,"fileIds":[%q]`, uuid.NewString())))
	if number("SELECT count(*) FROM agents.drafts") != 0 {
		t.Fatal("a draft was made")
	}
	call(owner, 204, "POST", base, good)
	call(owner, 204, "POST", base, good)
	d := look()
	if len(d.Sections) != 2 || d.Sections[0].Template != "The rent is [[rent]]." || len(d.Files) != 1 || d.Ready || d.Open != 2 || len(jobs.lines) != 0 {
		t.Fatalf("the outline: %+v, jobs %v", d, jobs.lines)
	}
	lease, demand, mine := d.Sections[0].Id, d.Sections[1].Id, uuid.New()
	outline := func(parts ...string) string { return `{"sections":[` + strings.Join(parts, ",") + `]}` }
	part := func(id uuid.UUID, heading, ask string) string {
		return fmt.Sprintf(`{"id":%q,"heading":%q,"ask":%q}`, id, heading, ask)
	}
	call(owner, 400, "PUT", one+"/outline", outline())
	call(owner, 400, "PUT", one+"/outline", outline(part(lease, " ", "")))
	call(owner, 400, "PUT", one+"/outline", outline(part(lease, "A", ""), part(lease, "A", "")))
	call(owner, 204, "PUT", one+"/outline", outline(part(mine, "Facts", "Tell the story"), part(lease, "The lease", "")))
	if d = look(); len(d.Sections) != 2 || d.Sections[0].Id != mine || d.Sections[1].Heading != "The lease" || d.Sections[1].Template == "" {
		t.Errorf("the new outline: %+v", d.Sections)
	}
	call(owner, 404, "PUT", "/draft-sections/"+demand.String()+"/versions", `{"version":1}`) // it was taken out

	run := uuid.New()
	writing := fmt.Sprintf(`{"id":%q}`, run)
	call(owner, 202, "POST", one+"/write", writing)
	call(owner, 202, "POST", one+"/write", writing)
	if n := number("SELECT count(*) FROM agents.draft_sections WHERE status='queued' AND run_id=$1", run); n != 2 || number("SELECT count(*) FROM agents.draft_runs") != 1 {
		t.Errorf("%d sections wait", n)
	}
	call(owner, 400, "POST", one+"/write", fmt.Sprintf(`{"id":%q}`, uuid.New()))                                        // nothing is left to write
	call(owner, 400, "PUT", one+"/outline", outline(part(mine, "Facts", "")))                                           // the other one is being written
	call(owner, 400, "POST", "/draft-sections/"+mine.String()+"/paragraphs", fmt.Sprintf(`{"id":%q,"text":"x"}`, mine)) // so is this
	call(owner, 400, "PUT", one+"/ready", `{"ready":true}`)
	call(owner, 202, "POST", one+"/stop", "")

	// What the engine would have written.
	gap, loose := uuid.New(), uuid.New()
	sql("UPDATE agents.draft_sections SET status='written', version=1 WHERE run_id=$1", run)
	sql("UPDATE agents.draft_runs SET status='done'")
	sql("INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text) VALUES ($1,$3,$4,$5,1,1,'check','The rent is [[rent]].'),($2,$3,$4,$6,1,1,'check','We ask for it.')", gap, loose, firm, matter, lease, mine)
	if d = look(); d.Open != 2 || d.Working {
		t.Errorf("open: %d", d.Open)
	}
	paragraph := func(id uuid.UUID) string { return "/draft-paragraphs/" + id.String() }
	change := func(action, words string) string { return fmt.Sprintf(`{"action":%q,"text":%q}`, action, words) }
	writes := map[string][2]string{
		"outline": {"PUT " + one + "/outline", outline(part(mine, "Facts", ""))}, "write": {"POST " + one + "/write", fmt.Sprintf(`{"id":%q}`, uuid.New())}, "stop": {"POST " + one + "/stop", ""}, "ready": {"PUT " + one + "/ready", `{"ready":true}`},
		"version": {"PUT /draft-sections/" + lease.String() + "/versions", `{"version":1}`}, "add": {"POST /draft-sections/" + lease.String() + "/paragraphs", fmt.Sprintf(`{"id":%q,"text":"x"}`, uuid.New())},
		"edit": {"PUT " + paragraph(loose), change("edited", "Mine now")}, "source": {"POST " + paragraph(loose) + "/source", fmt.Sprintf(`{"id":%q}`, uuid.New())},
	}
	before := len(jobs.lines)
	for name, w := range writes {
		method, path, _ := strings.Cut(w[0], " ")
		for _, who := range []uuid.UUID{viewer, stranger, abroad} {
			if call(who, 404, method, path, w[1]); t.Failed() {
				t.Fatalf("%s was open to someone who may not", name)
			}
		}
	}
	for _, path := range []string{base, one, one + "/export", "/draft-sections/" + lease.String() + "/versions", paragraph(loose)} {
		call(viewer, 200, "GET", path, "")
		call(stranger, 404, "GET", path, "")
		call(abroad, 404, "GET", path, "")
	}
	if len(jobs.lines) != before {
		t.Errorf("work began for someone who may not: %v", jobs.lines)
	}

	call(owner, 400, "PUT", paragraph(gap), `{"action":"confirmed"}`)                   // a gap cannot be waved through
	call(owner, 400, "PUT", paragraph(gap), change("edited", "bad \x01 letter"))        // a Word file cannot hold it
	call(owner, 400, "POST", paragraph(gap)+"/source", fmt.Sprintf(`{"id":%q}`, gap))   // nor can a gap have a source
	call(owner, 204, "PUT", paragraph(gap), change("edited", "The rent is [[a sum]].")) // still a gap
	call(owner, 400, "PUT", one+"/ready", `{"ready":true}`)
	call(owner, 204, "PUT", paragraph(gap), change("edited", "The rent is Rs. 25,000."))
	call(owner, 400, "PUT", one+"/ready", `{"ready":true}`) // the other is open
	call(owner, 204, "PUT", paragraph(loose), `{"action":"confirmed"}`)
	call(owner, 204, "PUT", one+"/ready", `{"ready":true}`)
	if d = look(); !d.Ready || d.Open != 0 || d.Sections[1].Paragraphs[0].Kind != "lawyer" || !d.Sections[0].Paragraphs[0].Confirmed {
		t.Errorf("a settled draft: %+v", d)
	}
	call(owner, 204, "PUT", paragraph(loose), `{"action":"reopened"}`)
	if d = look(); d.Ready || d.Open != 1 {
		t.Errorf("a mark taken back leaves it ready: %+v", d)
	}
	search := fmt.Sprintf(`{"id":%q}`, uuid.New())
	call(owner, 202, "POST", paragraph(loose)+"/source", search)
	call(owner, 202, "POST", paragraph(loose)+"/source", search)
	call(owner, 400, "POST", paragraph(loose)+"/source", fmt.Sprintf(`{"id":%q}`, uuid.New())) // one search at a time
	if d = look(); d.Searching == nil || *d.Searching != loose {
		t.Errorf("it does not say what is being looked for")
	}
	sql("UPDATE agents.draft_runs SET status='done'")

	// A paragraph goes where it was put, and sending it twice adds it once.
	first, between := uuid.New(), uuid.New()
	paragraphs := "/draft-sections/" + mine.String() + "/paragraphs"
	add := fmt.Sprintf(`{"id":%q,"text":"Last."}`, uuid.New())
	call(owner, 204, "POST", paragraphs, strings.Replace(add, "}", fmt.Sprintf(`,"after":%q}`, loose), 1))
	call(owner, 204, "POST", paragraphs, fmt.Sprintf(`{"id":%q,"text":"Second.","after":%q}`, between, loose))
	for range 2 {
		call(owner, 204, "POST", paragraphs, fmt.Sprintf(`{"id":%q,"text":"First."}`, first))
	}
	call(owner, 404, "POST", paragraphs, fmt.Sprintf(`{"id":%q,"text":"x","after":%q}`, uuid.New(), gap)) // a paragraph of another section
	var order []string
	for _, b := range look().Sections[0].Paragraphs {
		order = append(order, b.Text)
	}
	if strings.Join(order, " ") != "First. We ask for it. Second. Last." {
		t.Errorf("the order is %v", order)
	}
	call(owner, 204, "PUT", paragraph(between), `{"action":"removed"}`)
	call(owner, 404, "PUT", paragraph(between), `{"action":"confirmed"}`)

	// Earlier words and versions stay.
	if got := call(owner, 200, "GET", paragraph(gap), ""); !strings.Contains(got, `"before":"The rent is [[rent]]."`) || !strings.Contains(got, `"mine":true`) {
		t.Errorf("the history: %s", got)
	}
	sql("INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text) VALUES ($1,$2,$3,$4,2,1,'template','Second try.')", uuid.New(), firm, matter, lease)
	sql("UPDATE agents.draft_sections SET version=2 WHERE id=$1", lease)
	call(owner, 404, "PUT", paragraph(gap), `{"action":"removed"}`) // it is not in use now
	versions := "/draft-sections/" + lease.String() + "/versions"
	call(owner, 404, "PUT", versions, `{"version":9}`)
	call(owner, 204, "PUT", versions, `{"version":1}`)
	if got := call(owner, 200, "GET", versions, ""); strings.Count(got, `"version":`) != 2 || look().Sections[1].Paragraphs[0].Text != "The rent is Rs. 25,000." {
		t.Errorf("the versions: %s", got)
	}
	// A section written by hand from the start.
	own := uuid.New()
	call(owner, 204, "PUT", one+"/outline", outline(part(lease, "The lease", ""), part(own, "End", "")))
	call(owner, 204, "POST", "/draft-sections/"+own.String()+"/paragraphs", fmt.Sprintf(`{"id":%q,"text":"Yours truly."}`, uuid.New()))
	call(owner, 204, "PUT", one+"/ready", `{"ready":true}`)
	if got := call(viewer, 200, "GET", base, ""); !strings.Contains(got, `"ready":true`) || !strings.Contains(got, `"template":"Notice"`) {
		t.Errorf("the list: %s", got)
	}
}
