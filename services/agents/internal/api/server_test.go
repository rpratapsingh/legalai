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
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type core struct{ corepb.MatterServiceClient }

func (core) StartWork(context.Context, *corepb.StartWorkRequest, ...grpc.CallOption) (*corepb.StartWorkResponse, error) {
	return &corepb.StartWorkResponse{}, nil // the row rules must hold even if core let this through
}

type threads struct{ rpb.ThreadServiceClient }

func (threads) OpenThread(context.Context, *rpb.OpenThreadRequest, ...grpc.CallOption) (*rpb.OpenThreadResponse, error) {
	return &rpb.OpenThreadResponse{}, nil
}

// ReadThread knows one other thread.
func (threads) ReadThread(_ context.Context, in *rpb.ReadThreadRequest, _ ...grpc.CallOption) (*rpb.ReadThreadResponse, error) {
	if in.ThreadId != otherThread || in.MatterId == "" {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &rpb.ReadThreadResponse{}, nil
}

const otherThread = "0b1c2d3e-0000-4000-8000-000000000002"

type law struct{ cpb.CorpusServiceClient }

func (law) GetTreatment(_ context.Context, in *cpb.GetTreatmentRequest, _ ...grpc.CallOption) (*cpb.GetTreatmentResponse, error) {
	return &cpb.GetTreatmentResponse{JudgmentsChecked: 9, ByPassage: map[string]*cpb.Treatment{in.PassageIds[0]: {Negative: []*cpb.LaterEvent{{Kind: "doubted"}}}}}, nil
}

type log struct{ lines []string }

func (l *log) StartTask(context.Context, uuid.UUID, int, bool) error {
	l.lines = append(l.lines, "task")
	return nil
}
func (l *log) AskPart(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "part")
	return nil
}
func (l *log) FillTable(context.Context, uuid.UUID, int) error {
	l.lines = append(l.lines, "fill")
	return nil
}
func (l *log) WriteDraft(context.Context, uuid.UUID, int) error {
	l.lines = append(l.lines, "write")
	return nil
}
func (l *log) StopDraft(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "stop draft")
	return nil
}
func (l *log) ReviewContract(context.Context, uuid.UUID, int) error {
	l.lines = append(l.lines, "contract")
	return nil
}
func (l *log) StopContract(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "stop contract")
	return nil
}
func (l *log) Brief(_ context.Context, matter, _ uuid.UUID) error {
	l.lines = append(l.lines, "brief "+matter.String())
	return nil
}
func (l *log) FindProblems(context.Context, uuid.UUID, int) error {
	l.lines = append(l.lines, "problems")
	return nil
}
func (l *log) StopProblems(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "stop problems")
	return nil
}
func (l *log) FindRelations(context.Context, uuid.UUID, int) error {
	l.lines = append(l.lines, "relations")
	return nil
}
func (l *log) StopRelations(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "stop relations")
	return nil
}
func (l *log) StopTable(context.Context, uuid.UUID) error {
	l.lines = append(l.lines, "stop table")
	return nil
}
func (l *log) Tell(_ context.Context, _ uuid.UUID, what string) error {
	l.lines = append(l.lines, "tell "+what)
	return nil
}

func (l *log) Start(context.Context, uuid.UUID) error { l.lines = append(l.lines, "start"); return nil }
func (l *log) Decide(_ context.Context, _ uuid.UUID, c string) error {
	l.lines = append(l.lines, c)
	return nil
}

func TestWhoCanDoWhat(t *testing.T) {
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
	firm, client, matter, run, date, finding := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	known, err := recipes.Load()
	if err != nil {
		t.Fatal(err)
	}
	agents, err := recipes.LoadAgents()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Core: core{}, Threads: threads{}, Law: law{}, Jobs: jobs, Recipes: known, Agents: agents, Key: pub}))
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
	base, start := "/matters/"+matter.String(), `{"id":"`+run.String()+`","recipe":"chronology","planFirst":true}`
	call(stranger, 404, "POST", base+"/chronology-runs", start)
	call(viewer, 404, "POST", base+"/chronology-runs", start)
	if len(jobs.lines) != 0 {
		t.Fatal("work began for someone who may not edit")
	}
	call(owner, 400, "POST", base+"/chronology-runs", `{"id":"`+run.String()+`","recipe":"delete everything"}`)
	call(owner, 202, "POST", base+"/chronology-runs", start)
	call(owner, 202, "POST", base+"/chronology-runs", start)
	sql("UPDATE agents.chronology_runs SET status='waiting'")
	sql("INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence) VALUES ($1,$2,$3,$4,'a.pdf',$4,1,0,'2024-03-14',false,'14 March 2024','Served on 14 March 2024.')", date, firm, matter, uuid.New())
	sql("INSERT INTO agents.date_checks (id,firm_id,matter_id,date_id,kind) VALUES ($1,$2,$3,$4,'possible_deadline')", finding, firm, matter, date)

	paths := map[string]string{base + "/chronology-runs": `"title":"Chronology"`, "/chronology-runs/" + run.String(): `"parts":`, base + "/dates": `"day":"2024-03-14"`, base + "/date-checks": `"possible_deadline"`}
	for p, has := range paths {
		for _, who := range []uuid.UUID{owner, viewer} {
			if got := call(who, 200, "GET", p, ""); !strings.Contains(got, has) {
				t.Errorf("%s gave %s", p, got)
			}
		}
		call(stranger, 404, "GET", p, "")
	}
	waits := func(who uuid.UUID) bool { return strings.Contains(call(who, 200, "GET", "/waiting", ""), run.String()) }
	if !waits(owner) || waits(viewer) || waits(stranger) {
		t.Error("the plan waits for the wrong people")
	}
	for _, who := range []uuid.UUID{viewer, stranger} {
		call(who, 404, "POST", "/chronology-runs/"+run.String()+"/approve", "")
		call(who, 404, "POST", "/chronology-runs/"+run.String()+"/stop", "")
		call(who, 404, "PUT", "/dates/"+date.String()+"/review", `{"review":"confirmed"}`)
		call(who, 404, "PUT", "/date-checks/"+finding.String()+"/review", `{"review":"confirmed"}`)
	}
	call(owner, 400, "PUT", "/dates/"+date.String()+"/review", `{"review":"maybe"}`)
	call(owner, 204, "PUT", "/dates/"+date.String()+"/review", `{"review":"confirmed"}`)
	call(owner, 204, "PUT", "/date-checks/"+finding.String()+"/review", `{"review":"dismissed"}`)

	// Time limits: the lawyer types the start, our code works out the end.
	open, hours, about := uuid.New(), uuid.New(), uuid.New()
	for id, row := range map[uuid.UUID][2]string{open: {"month", ""}, hours: {"hour", "hours"}} {
		sql(`INSERT INTO agents.time_limits (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,written,sentence,amount,unit,backwards,cannot)
			VALUES ($1,$2,$3,$4,'a.pdf',$4,1,0,'within one month of receipt','Pay within one month of receipt.',1,$5,false,$6)`, id, firm, matter, uuid.New(), row[0], row[1])
	}
	sql("INSERT INTO agents.date_checks (id,firm_id,matter_id,time_limit_id,kind) VALUES ($1,$2,$3,$4,'time_limit')", about, firm, matter, open)
	item, inFindings := "/time-limits/"+open.String(), "/date-checks/"+about.String()+"/review"
	for _, who := range []uuid.UUID{viewer, stranger} {
		call(who, 404, "PUT", item+"/start", `{"day":"2024-01-31"}`)
		call(who, 404, "PUT", item+"/review", `{"review":"dismissed"}`)
		call(who, 404, "PUT", item+"/review", `{"review":"confirmed"}`)
	}
	if got := call(viewer, 200, "GET", base+"/dates", ""); !strings.Contains(got, `"startFrom":"unknown"`) || !strings.Contains(got, "This limit is in hours") || strings.Contains(got, `"ends"`) {
		t.Errorf("limits before a start: %s", got)
	}
	call(owner, 400, "PUT", item+"/review", `{"review":"confirmed"}`) // there is no date to confirm
	call(owner, 400, "PUT", inFindings, `{"review":"confirmed"}`)
	call(owner, 400, "PUT", item+"/start", `{"day":"31 January"}`)
	call(owner, 400, "PUT", item+"/start", `{"day":"2024-02-30"}`)
	call(owner, 400, "PUT", "/time-limits/"+hours.String()+"/start", `{"day":"2024-01-31"}`)
	call(owner, 404, "PUT", "/time-limits/"+uuid.NewString()+"/start", `{"day":"2024-01-31"}`)
	call(owner, 204, "PUT", item+"/start", `{"day":"2024-01-31"}`)
	for _, p := range []string{base + "/dates", base + "/date-checks"} {
		if got := call(owner, 200, "GET", p, ""); !strings.Contains(got, `"ends":"2024-02-29"`) || !strings.Contains(got, `"startFrom":"lawyer"`) || !strings.Contains(got, "Holidays and court rules are not considered") {
			t.Errorf("%s after a start: %s", p, got)
		}
	}
	call(owner, 400, "PUT", item+"/review", `{"review":"confirmed"}`) // which date?
	call(owner, 400, "PUT", item+"/review", `{"review":"confirmed","ends":"2024-03-01"}`)
	call(owner, 204, "PUT", item+"/review", `{"review":"confirmed","ends":"2024-02-29"}`)
	call(owner, 204, "PUT", inFindings, `{"review":"confirmed","ends":"2024-02-29"}`)
	call(owner, 204, "PUT", "/time-limits/"+hours.String()+"/review", `{"review":"confirmed"}`)
	// Another start gives another date, which nobody has confirmed.
	call(owner, 204, "PUT", item+"/start", `{"day":"2024-03-10"}`)
	var reviews string
	if err := admin.QueryRow(ctx, "SELECT l.review||' '||f.review||' '||l.ends FROM agents.time_limits l JOIN agents.date_checks f ON f.time_limit_id=l.id").Scan(&reviews); err != nil || reviews != "open open 2024-04-10" {
		t.Errorf("after a new start: %q, %v", reviews, err)
	}

	call(owner, 202, "POST", "/chronology-runs/"+run.String()+"/approve", "")
	call(owner, 202, "POST", "/chronology-runs/"+run.String()+"/stop", "")
	if got := strings.Join(jobs.lines, " "); got != "start start go stop" {
		t.Errorf("the job was told %q", got)
	}
	sql("UPDATE agents.chronology_runs SET status='finished'")
	call(owner, 404, "POST", "/chronology-runs/"+run.String()+"/approve", "")
	// A start that never reached Temporal.
	sql("UPDATE agents.chronology_runs SET status='planning', created_at=now()-interval '1 hour'")
	if got := call(owner, 200, "GET", base+"/chronology-runs", ""); !strings.Contains(got, "did not start") {
		t.Errorf("a lost start still looks busy: %s", got)
	}
}

// decisions stands in for core's log of a lawyer's decisions.
type decisions struct{}

func (decisions) LogDecision(context.Context, *corepb.LogDecisionRequest, ...grpc.CallOption) (*corepb.LogDecisionResponse, error) {
	return &corepb.LogDecisionResponse{}, nil
}
