package api

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/xuri/excelize/v2"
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
	log   *exports
}

// exports stands in for the activity log.
type exports struct {
	lines []string
	down  bool
}

func (s shelf) RecordExport(_ context.Context, in *corepb.RecordExportRequest, _ ...grpc.CallOption) (*corepb.RecordExportResponse, error) {
	if s.log.down {
		return nil, errors.New("down")
	}
	s.log.lines = append(s.log.lines, in.What+" "+in.Format)
	return &corepb.RecordExportResponse{}, nil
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
	jobs, written := &log{}, &exports{}
	srv := httptest.NewServer(New(Needs{DB: db, Core: shelf{files: files, log: written}, Threads: threads{}, Law: law{}, Jobs: jobs, Table: recipe, Key: pub}))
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

	// Anyone on the matter can take the table out, and it is written down first.
	review(owner, 204, cell, `{"action":"corrected","text":"=1+1"}`)
	raw := call(viewer, 200, "GET", one+"/export?as=excel", "")
	book, err := excelize.OpenReader(strings.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if rows, _ := book.GetRows("Table"); len(rows) != 7 || rows[4][1] != "Rent" || rows[5][1] != "=1+1" || rows[5][2] != "Not read" || !strings.Contains(rows[2][0], "1 of 4 answers were reviewed") {
		t.Errorf("the sheet holds %q", rows)
	}
	if rows, _ := book.GetRows("Sources"); len(rows) != 5 || rows[1][4] != "Corrected by a lawyer" || !strings.Contains(rows[1][6], "“pay Rs. 25,000/-” (page 3)") {
		t.Errorf("the sources are %q", rows)
	}
	if f, _ := book.GetCellFormula("Table", "B6"); f != "" {
		t.Errorf("a lawyer's words became a formula: %s", f)
	}
	if doc := call(viewer, 200, "GET", one+"/export?as=word", ""); !strings.HasPrefix(doc, "PK") {
		t.Error("that is no Word file")
	}
	// An end date is ours, not the document's, and the file says so.
	limit := uuid.New()
	sql(`INSERT INTO agents.limits (id,firm_id,project_id,document_id,document_name,passage_id,page,position,written,sentence,amount,unit,backwards,start_day,start_written,ends)
		VALUES ($1,$2,$3,$1,'notice.pdf',$1,1,0,'within fifteen days','Pay within fifteen days of 14 March 2024.',15,'day',false,'2024-03-14','14 March 2024','2024-03-29')`, limit, firm, project)
	sql("INSERT INTO agents.findings (id,firm_id,project_id,limit_id,kind) VALUES ($1,$2,$3,$4,'time_limit')", uuid.New(), firm, project, limit)
	if book, err := excelize.OpenReader(strings.NewReader(call(viewer, 200, "GET", "/projects/"+project.String()+"/dates/export?as=excel", ""))); err != nil {
		t.Error(err)
	} else if rows, _ := book.GetRows("Time limits"); len(rows) != 2 || rows[0][3] != "Ends (worked out by us)" || rows[1][3] != "29 Mar 2024" || rows[1][5] != "notice.pdf" {
		t.Errorf("the time limits are %q", rows)
	}
	call(viewer, 200, "GET", "/projects/"+project.String()+"/findings/export?as=word", "")
	if got := strings.Join(written.lines, ", "); got != "table excel, table word, chronology excel, findings word" {
		t.Errorf("the activity log says %s", got)
	}
	call(stranger, 404, "GET", one+"/export?as=excel", "")
	call(stranger, 404, "GET", "/projects/"+project.String()+"/dates/export?as=excel", "")
	call(stranger, 404, "GET", "/projects/"+project.String()+"/findings/export?as=excel", "")
	call(viewer, 400, "GET", one+"/export?as=pdf", "")
	if len(written.lines) != 4 {
		t.Errorf("a file that was refused was logged: %v", written.lines)
	}
	written.down = true
	if got := call(viewer, 500, "GET", one+"/export?as=excel", ""); strings.Contains(got, "PK") {
		t.Error("a file was given without a line in the log")
	}

	// Memory: anyone on the matter reads it, editors change it.
	mine, shown := uuid.New(), "/projects/"+project.String()+"/notes"
	note := `{"id":"` + mine.String() + `","text":" The client is the buyer. "}`
	call(stranger, 404, "GET", shown, "")
	call(stranger, 404, "POST", shown, note)
	call(viewer, 404, "POST", shown, note)
	call(owner, 400, "POST", shown, `{"id":"`+uuid.NewString()+`","text":"  "}`)
	call(owner, 204, "POST", shown, note)
	call(owner, 204, "POST", shown, note)
	theirs := uuid.New()
	sql("INSERT INTO agents.notes (id,firm_id,project_id,text,state,task_id) VALUES ($1,$2,$3,'The agent suggests this.','proposed',$4)", theirs, firm, project, uuid.New())
	if got := call(viewer, 200, "GET", shown, ""); strings.Count(got, `"text"`) != 2 || !strings.Contains(got, `"text":"The client is the buyer."`) || strings.Index(got, `"proposed"`) > strings.Index(got, `"saved"`) {
		t.Errorf("the memory: %s", got)
	}
	for _, who := range []uuid.UUID{stranger, viewer} {
		call(who, 404, "PUT", "/notes/"+theirs.String(), `{"text":"x"}`)
		call(who, 404, "DELETE", "/notes/"+theirs.String(), "")
	}
	call(owner, 204, "PUT", "/notes/"+theirs.String(), `{"text":"Better words."}`)
	if number("SELECT count(*) FROM agents.notes WHERE state='saved' AND text='Better words.'") != 1 {
		t.Error("the proposal was not saved")
	}
	sql("INSERT INTO agents.notes (id,firm_id,project_id,text,state,saved_by) SELECT gen_random_uuid(),$1,$2,'n'||g,'saved',$3 FROM generate_series(1,48) g", firm, project, owner)
	call(owner, 400, "POST", shown, `{"id":"`+uuid.NewString()+`","text":"One too many."}`)
	call(owner, 204, "PUT", "/notes/"+mine.String(), `{"text":"The client is the seller."}`) // changing one needs no new place
	call(owner, 204, "DELETE", "/notes/"+mine.String(), "")
	call(owner, 404, "DELETE", "/notes/"+mine.String(), "")

	// Problems: who may look for them, and who may decide.
	issue, hunt := uuid.New(), "/projects/"+project.String()+"/issues"
	sql("INSERT INTO agents.issues (id,firm_id,project_id,kind,serious,title,sources,found_by) VALUES ($1,$2,$3,'contradiction','high','They disagree on the rent.',$4,'run')", issue, firm, project,
		`[{"passageId":"a","title":"lease.pdf","page":1,"quote":"Rs. 25,000"},{"passageId":"b","title":"scan.pdf","page":1,"quote":"Rs. 20,000"}]`)
	if _, err := admin.Exec(ctx, "INSERT INTO agents.issues (id,firm_id,project_id,kind,serious,title,sources,found_by) VALUES ($1,$2,$3,'contradiction','high','x','[{}]','run')", uuid.New(), firm, project); err == nil {
		t.Error("a contradiction with one source was stored")
	}
	looking := `{"id":"` + uuid.NewString() + `"}`
	call(stranger, 404, "GET", hunt, "")
	call(viewer, 404, "POST", hunt, looking)
	call(stranger, 404, "POST", hunt, looking)
	call(owner, 202, "POST", hunt, looking)
	call(owner, 202, "POST", hunt, looking)
	call(owner, 400, "POST", hunt, `{"id":"`+uuid.NewString()+`"}`) // one at a time
	decide := "/issues/" + issue.String() + "/review"
	call(viewer, 404, "PUT", decide, `{"review":"accepted"}`)
	call(owner, 400, "PUT", decide, `{"review":"perhaps"}`)
	call(owner, 204, "PUT", decide, `{"review":"accepted"}`)
	if got := call(viewer, 200, "GET", hunt, ""); !strings.Contains(got, `"review":"accepted"`) || strings.Count(got, `"quote"`) != 2 || !strings.Contains(got, `"status":"working"`) {
		t.Errorf("the problems: %s", got)
	}
	written.down = false
	if book, err := excelize.OpenReader(strings.NewReader(call(viewer, 200, "GET", "/projects/"+project.String()+"/findings/export?as=excel", ""))); err != nil {
		t.Error(err)
	} else if dates, _ := book.GetRows("Dates to check"); len(dates) != 2 || dates[1][1] != "Ends 29 March 2024 (worked out by us)" {
		t.Errorf("the dates to check are %q", dates)
	} else if rows, _ := book.GetRows("Problems"); len(rows) != 6 || rows[5][4] != "Accepted by a lawyer" || !strings.Contains(rows[5][3], "“Rs. 20,000” (scan.pdf, page 1)") {
		t.Errorf("the export holds %q", rows)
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
