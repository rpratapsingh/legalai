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
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// briefCore stands in for core: which files are ready, and the monthly limit.
type briefCore struct {
	core
	ready []string
	since time.Time // when they were ready
	down  bool
}

func (c briefCore) ListReadyFiles(context.Context, *corepb.ListReadyFilesRequest, ...grpc.CallOption) (*corepb.ListReadyFilesResponse, error) {
	if c.down {
		return nil, status.Error(codes.Unavailable, "core is down")
	}
	out := &corepb.ListReadyFilesResponse{}
	for _, id := range c.ready {
		out.Files = append(out.Files, &corepb.ReadyFile{Id: id, Name: "f.pdf", ReadyAt: c.since.UnixMicro()})
	}
	return out, nil
}
func (briefCore) CheckLimit(context.Context, *corepb.CheckLimitRequest, ...grpc.CallOption) (*corepb.CheckLimitResponse, error) {
	return &corepb.CheckLimitResponse{}, nil
}

type formModel struct{ mpb.ModelGatewayServiceClient }
type said struct {
	grpc.ClientStream
	text string
	done bool
}

func (s *said) Recv() (*mpb.GenerateResponse, error) {
	if s.done {
		return nil, io.EOF
	}
	s.done = true
	return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: s.text}}, nil
}
func (formModel) Generate(context.Context, *mpb.GenerateRequest, ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	return &said{text: `{"name":"Example Pumps v. Sample Mills","clientName":"Example Pumps","kind":"litigation","opposingParty":"Sample Mills","court":"Bombay High Court",
		"caseNumber":"","clientGoal":"Recover the price of the seals","practiceAreas":["commercial disputes","", "recovery"],"ourSide":"plaintiff"}`}, nil
}

func TestTheDashboard(t *testing.T) {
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
	notice, trashed := uuid.NewString(), uuid.NewString()
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Core: briefCore{ready: []string{notice}}, Jobs: jobs, Models: formModel{}, Key: pub}))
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
	base := "/matters/" + matter.String() + "/brief"
	if got := call(owner, 200, "GET", base, ""); !strings.Contains(got, `"state":"none"`) || !strings.Contains(got, `"paragraphs":[]`) {
		t.Errorf("before any: %s", got)
	}
	// A finished summary, and a newer one being written.
	sql(`INSERT INTO agents.briefs (id,firm_id,matter_id,started_by,status,paragraphs,removed,created_at,finished_at) VALUES ($1,$2,$3,$4,'done',$5,1,now()-interval '1 hour',now()-interval '50 minutes')`,
		uuid.New(), firm, matter, owner, `[{"text":"Example Pumps demands Rs. 4,86,000.","sources":[{"fileId":"`+notice+`","title":"notice.pdf","passageId":"`+uuid.NewString()+`","page":1,"quote":"demands Rs. 4,86,000"}]},`+
			`{"text":"Sample Mills refuses.","sources":[{"fileId":"`+trashed+`","title":"reply.pdf","passageId":"`+uuid.NewString()+`","page":2,"quote":"refuses to pay"}]}]`)
	sql(`INSERT INTO agents.briefs (id,firm_id,matter_id,started_by) VALUES ($1,$2,$3,$4)`, uuid.New(), firm, matter, owner)
	file := uuid.New()
	sql(`INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence,kind) VALUES
		($1,$2,$3,$4,'notice.pdf',$4,1,0,(now() AT TIME ZONE 'Asia/Kolkata')::date + 14,false,'in two weeks','Reply within two weeks.','deadline'),
		($5,$2,$3,$4,'notice.pdf',$4,1,1,'2020-01-01',false,'1 January 2020','Paid on 1 January 2020.','deadline')`, uuid.New(), firm, matter, file, uuid.New())
	for kind, n := range map[string]int{"contradiction": 2, "missing_paper": 1, "risk": 1} {
		for i := range n {
			sources := `[{"passageId":"p","title":"a.pdf","page":1,"quote":"q"}]`
			if kind == "contradiction" {
				sources = `[{"passageId":"p","title":"a.pdf","page":1,"quote":"q"},{"passageId":"r","title":"b.pdf","page":1,"quote":"r"}]`
			}
			sql(`INSERT INTO agents.problems (id,firm_id,matter_id,kind,serious,title,sources,found_by) VALUES ($1,$2,$3,$4,'high',$5,$6,'run')`, uuid.New(), firm, matter, kind, kind+string(rune('a'+i)), sources)
		}
	}
	for _, who := range []uuid.UUID{owner, viewer} {
		got := call(who, 200, "GET", base, "")
		for _, want := range []string{`"state":"working"`, `Example Pumps demands`, `"hidden":1`, `"removed":1`, `"disagreements":2`, `"missing":1`, `"risks":1`, `"dates":2`, `"sentence":"Reply within two weeks."`} {
			if !strings.Contains(got, want) {
				t.Errorf("the dashboard lacks %s: %s", want, got)
			}
		}
		if strings.Contains(got, "Sample Mills refuses") || strings.Contains(got, "1 January 2020") {
			t.Errorf("a file in the trash or a past date is shown: %s", got)
		}
	}
	call(stranger, 404, "GET", base, "")

	ask := `{"id":"` + uuid.NewString() + `"}`
	call(viewer, 404, "POST", base, ask)
	call(stranger, 404, "POST", base, ask)
	if len(jobs.lines) != 0 {
		t.Fatal("someone who may not edit started it")
	}
	call(owner, 202, "POST", base, ask)
	if strings.Join(jobs.lines, " ") != "brief "+matter.String() {
		t.Errorf("the job was told %v", jobs.lines)
	}

	// A new matter's form from a lawyer's words. A court they did not write is dropped.
	got := call(owner, 200, "POST", "/matter-form", `{"description":"Example Pumps wants the price of forty seals from Sample Mills, which says they arrived damaged."}`)
	for _, want := range []string{`"clientName":"Example Pumps"`, `"opposingParty":"Sample Mills"`, `"court":""`, `"practiceAreas":["commercial disputes","recovery"]`, `"description":"Example Pumps wants`} {
		if !strings.Contains(got, want) {
			t.Errorf("the form lacks %s: %s", want, got)
		}
	}
	call(owner, 400, "POST", "/matter-form", `{"description":"   "}`)
}
