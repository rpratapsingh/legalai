package api

import (
	"context"
	"crypto/ed25519"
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
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type shelf struct {
	core
	files []*corepb.ReadyDocument
}

func (s shelf) ListReadyDocuments(context.Context, *corepb.ListReadyDocumentsRequest, ...grpc.CallOption) (*corepb.ListReadyDocumentsResponse, error) {
	return &corepb.ListReadyDocumentsResponse{Documents: s.files}, nil
}

func TestWhoCanUseATable(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := tenantdb.Open(ctx, app, "")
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
	number := func(q string) (n int) {
		t.Helper()
		if err := admin.QueryRow(ctx, q).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firm, client, project, table := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.users (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.projects (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", project, firm, client)
	sql("INSERT INTO core.project_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, project, owner, viewer)
	recipe, err := recipes.LoadTable()
	if err != nil {
		t.Fatal(err)
	}
	files := []*corepb.ReadyDocument{{Id: uuid.NewString(), Name: "lease.pdf", Pages: 4}, {Id: uuid.NewString(), Name: "scan.pdf", Pages: 3, UnreadPages: []int32{2, 3}}, {Id: uuid.NewString(), Name: "late.pdf", Pages: 1}}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Core: shelf{files: files}, Threads: threads{}, Law: law{}, Jobs: jobs, Table: recipe, Key: pub}))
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
	base, one := "/projects/"+project.String()+"/tables", "/tables/"+table.String()
	column := func(kind, more string) string {
		return fmt.Sprintf(`{"title":"Rent","question":"What is the rent?","kind":%q%s}`, kind, more)
	}
	new := func(columns, documents string) string {
		return fmt.Sprintf(`{"id":%q,"title":"Leases","columns":[%s]%s}`, table, columns, documents)
	}
	two := fmt.Sprintf(`,"documents":[%q,%q]`, files[0].Id, files[1].Id)
	if got := call(viewer, 200, "GET", "/table-suggestions", ""); !strings.Contains(got, `"cells":2000`) || !strings.Contains(got, "Arbitration") {
		t.Errorf("suggestions: %s", got)
	}
	good := new(column("amount", "")+","+column("choice", `,"choices":["Mumbai","Delhi"]`), two)
	call(stranger, 404, "POST", base, good)
	call(viewer, 404, "POST", base, good)
	call(stranger, 404, "POST", base, new(column("poem", ""), two)) // hidden comes before wrong
	for name, body := range map[string]string{
		"no column": new("", two), "an unknown kind": new(column("poem", ""), two), "one choice": new(column("choice", `,"choices":["a"]`), two),
		"a choice twice": new(column("choice", `,"choices":["a","A"]`), two), "no choices": new(column("choice", ""), two), "no title": strings.Replace(good, "Leases", " ", 1),
	} {
		if call(owner, 400, "POST", base, body); number("SELECT count(*) FROM agents.tables") != 0 {
			t.Fatalf("%s: a table was made", name)
		}
	}
	call(owner, 404, "POST", base, new(column("text", ""), fmt.Sprintf(`,"documents":[%q]`, uuid.NewString()))) // a file of another matter
	if len(jobs.lines) != 0 {
		t.Fatalf("work began: %v", jobs.lines)
	}
	call(owner, 202, "POST", base, good)
	call(owner, 202, "POST", base, good)
	if n := number("SELECT count(*) FROM agents.table_cells"); n != 4 || number("SELECT count(*) FROM agents.table_fills") != 1 || number("SELECT count(*) FROM agents.table_rows WHERE unread='2, 3'") != 1 {
		t.Errorf("sent twice, it makes one table of 4 cells: %d", n)
	}

	// The first run ends. One cell was found, one failed.
	sql("UPDATE agents.table_fills SET status='done', finished_at=now()")
	sql("UPDATE agents.table_cells SET status='not_found'")
	sql("UPDATE agents.table_cells SET status='failed' WHERE position=1")
	sql("UPDATE agents.table_cells SET status='found', answer='INR 25000', value='INR 25000' WHERE position=0")
	var cell, broken uuid.UUID
	if err := admin.QueryRow(ctx, "SELECT (SELECT id FROM agents.table_cells WHERE position=0), (SELECT id FROM agents.table_cells WHERE position=1)").Scan(&cell, &broken); err != nil {
		t.Fatal(err)
	}
	sql("INSERT INTO agents.cell_points VALUES ($1,1,$2,$3,'INR 25000','INR 25000','pay Rs. 25,000/-',$4,3)", cell, firm, project, uuid.New())
	if got := call(viewer, 200, "GET", one, ""); strings.Count(got, `"columnId"`) != 4 || !strings.Contains(got, `"answer":"INR 25000"`) || !strings.Contains(got, `"working":false`) {
		t.Errorf("the table: %s", got)
	}
	if got := call(viewer, 200, "GET", base, ""); !strings.Contains(got, `"cells":4`) || !strings.Contains(got, `"read":4`) || !strings.Contains(got, `"toCheck":1`) {
		t.Errorf("the list: %s", got)
	}
	for _, path := range []string{base, one, "/cells/" + cell.String()} {
		call(stranger, 404, "GET", path, "")
	}

	// A lawyer confirms, corrects and takes it back. What the AI found stays.
	review := func(who uuid.UUID, want int, id uuid.UUID, body string) {
		t.Helper()
		call(who, want, "PUT", "/cells/"+id.String(), body)
	}
	review(viewer, 404, cell, `{"action":"confirmed"}`)
	review(stranger, 404, cell, `{"action":"confirmed"}`)
	review(owner, 400, cell, `{"action":"deleted"}`)
	review(owner, 400, cell, `{"action":"corrected"}`)
	review(owner, 400, broken, `{"action":"confirmed"}`) // nothing was read, so there is nothing to confirm
	review(owner, 204, cell, `{"action":"confirmed"}`)
	review(owner, 204, cell, `{"action":"corrected","text":"INR 26000"}`)
	if got := call(viewer, 200, "GET", "/cells/"+cell.String(), ""); !strings.Contains(got, `"answer":"INR 25000"`) || !strings.Contains(got, `"edited":"INR 26000"`) || !strings.Contains(got, `"quote":"pay Rs. 25,000/-"`) ||
		strings.Count(got, `"mine":false`) != 2 || !strings.Contains(got, `"confirmed":true`) {
		t.Errorf("after a correction: %s", got)
	}
	review(owner, 204, cell, `{"action":"reopened"}`)
	if got := call(owner, 200, "GET", "/cells/"+cell.String(), ""); strings.Contains(got, `"edited":`) || !strings.Contains(got, `"confirmed":false`) || strings.Count(got, `"mine":true`) != 3 {
		t.Errorf("taken back, with every step kept: %s", got)
	}

	// A new column or file reads only the new cells. Nothing new tries the failed ones.
	grow := func(who uuid.UUID, want int, more string) string {
		t.Helper()
		id := uuid.NewString()
		call(who, want, "POST", one+"/fills", fmt.Sprintf(`{"id":%q%s}`, id, more))
		return id
	}
	grow(viewer, 404, "")
	grow(stranger, 404, "")
	waiting := func(fill string) int {
		return number("SELECT count(*) FROM agents.table_cells WHERE status='queued' AND fill_id='" + fill + "'")
	}
	if n := waiting(grow(owner, 202, `,"columns":[`+column("date", "")+`]`)); n != 2 {
		t.Errorf("a new column asks 2 files: %d", n)
	}
	if n := waiting(grow(owner, 202, fmt.Sprintf(`,"documents":[%q,%q]`, files[2].Id, files[0].Id))); n != 3 {
		t.Errorf("one new file answers 3 questions: %d", n)
	}
	if n := waiting(grow(owner, 202, "")); n != 1 {
		t.Errorf("one cell had failed: %d", n)
	}
	began := len(jobs.lines)
	if grow(owner, 202, ""); len(jobs.lines) != began || number("SELECT count(*) FROM agents.table_fills WHERE status='done'") != 2 {
		t.Errorf("with nothing to do, nothing starts: %v", jobs.lines[began:])
	}
	many := strings.TrimSuffix(strings.Repeat(column("text", "")+",", 19), ",")
	grow(owner, 400, `,"columns":[`+many+`]`)
	if n := number("SELECT count(*) FROM agents.table_columns"); n != 3 {
		t.Errorf("a table over the limit was half made: %d columns", n)
	}
	call(viewer, 404, "POST", one+"/stop", "")
	if call(owner, 202, "POST", one+"/stop", ""); strings.Join(jobs.lines[began:], ",") != "stop table,stop table,stop table" {
		t.Errorf("every run that works is stopped: %v", jobs.lines[began:])
	}
}
