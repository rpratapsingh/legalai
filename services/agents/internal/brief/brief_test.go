package brief

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/problems"
	"legalai.local/legalai/services/agents/internal/relations"
	"legalai.local/legalai/services/agents/internal/runs"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// flow runs BriefMatter with every step stood in for, and says what was done.
type flow struct {
	mu    sync.Mutex
	did   []string
	began []Began // what core answers, in turn; the last one repeats
	asked []bool
}

func (f *flow) note(s string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.did = append(f.did, s)
}

func (f *flow) run(t *testing.T, signals func(e *testsuite.TestWorkflowEnvironment)) string {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	e := suite.NewTestWorkflowEnvironment()
	e.RegisterWorkflowWithOptions(BriefMatter, workflow.RegisterOptions{Name: WorkflowName})
	e.RegisterWorkflowWithOptions(func(workflow.Context, string) error { return nil }, workflow.RegisterOptions{Name: runs.WorkflowName})
	e.RegisterWorkflowWithOptions(func(workflow.Context, string, int) error { f.note("problems"); return nil }, workflow.RegisterOptions{Name: problems.WorkflowName})
	e.RegisterWorkflowWithOptions(func(workflow.Context, string, int) error { f.note("relations"); return errors.New("it failed") }, workflow.RegisterOptions{Name: relations.WorkflowName})
	e.RegisterActivityWithOptions(&Activities{}, activity.RegisterOptions{Name: Prefix})
	e.OnActivity(Prefix+"Begin", mock.Anything, mock.Anything, mock.Anything).Return(func(_ context.Context, work string, asked bool) (Began, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.did = append(f.did, "begin "+work)
		f.asked = append(f.asked, asked)
		b := f.began[0]
		if len(f.began) > 1 {
			f.began = f.began[1:]
		}
		return b, nil
	})
	e.OnActivity(Prefix+"Start", mock.Anything, mock.Anything, mock.Anything).Return(func(context.Context, string, bool) (Round, error) {
		f.note("start")
		return Round{Chronology: uuid.NewString(), Problems: uuid.NewString(), Parallel: 2, Relations: uuid.NewString(), RelationsParallel: 2}, nil
	})
	e.OnActivity(Prefix+"Summarize", mock.Anything, mock.Anything).Return(func(context.Context, string) error { f.note("summarize"); return nil })
	e.OnActivity(Prefix+"Finish", mock.Anything, mock.Anything, mock.Anything).Return(func(_ context.Context, _, status string) error { f.note("finish " + status); return nil })
	e.OnActivity(Prefix+"End", mock.Anything, mock.Anything).Return(func(_ context.Context, work string) error { f.note("end " + work); return nil })
	signals(e)
	e.ExecuteWorkflow(WorkflowName, uuid.NewString(), 180)
	if err := e.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	return strings.Join(f.did, ", ")
}

func TestManyFilesStartOneRoundOnceNoneIsBeingRead(t *testing.T) {
	f := &flow{began: []Began{{May: true, Reading: 2}, {May: true, Begun: true}}}
	got := f.run(t, func(e *testsuite.TestWorkflowEnvironment) {
		e.RegisterDelayedCallback(func() { e.SignalWorkflow(Files, "w1") }, 0)
		e.RegisterDelayedCallback(func() { e.SignalWorkflow(Files, "w1") }, time.Minute)
		e.RegisterDelayedCallback(func() { e.SignalWorkflow(Files, "w2") }, 2*time.Minute) // another colleague's file
	})
	if want := "begin w2, begin w2, start, relations, problems, summarize, finish done, end w2"; got != want {
		t.Errorf("did %q, want %q", got, want)
	}
	if f.asked[0] {
		t.Error("files read were taken for a lawyer's request")
	}
}

func TestASwitchedOffFirmOnlyGivesTheWorkBack(t *testing.T) {
	f := &flow{began: []Began{{May: false}}}
	if got := f.run(t, func(e *testsuite.TestWorkflowEnvironment) {
		e.RegisterDelayedCallback(func() { e.SignalWorkflow(Files, "w1") }, 0)
	}); got != "begin w1, end w1" {
		t.Errorf("did %q", got)
	}
}

func TestALawyerWhoAsksIsNotKeptWaiting(t *testing.T) {
	f := &flow{began: []Began{{May: true, Begun: true}}}
	got := f.run(t, func(e *testsuite.TestWorkflowEnvironment) {
		e.RegisterDelayedCallback(func() { e.SignalWorkflow(Files, "theirs"); e.SignalWorkflow(Now, "mine") }, 0)
	})
	if got != "begin mine, start, relations, problems, summarize, finish done, end mine" || !f.asked[0] {
		t.Errorf("did %q, asked %v", got, f.asked)
	}
}

// world stands in for core, search and the model gateway. The database is real.
type world struct {
	t                  *testing.T
	admin              *pgx.Conn
	key                ed25519.PrivateKey
	firm, asha, matter uuid.UUID
	docs               []*corepb.ReadyFile
	text               map[string][]string
	started            []string
	reply              string
	mu                 sync.Mutex
	corepb.WorkServiceClient
}
type matters struct {
	corepb.MatterServiceClient
	*world
}
type search struct {
	spb.SearchServiceClient
	*world
}
type model struct {
	mpb.ModelGatewayServiceClient
	*world
}
type stream struct {
	grpc.ClientStream
	text string
	done bool
}

func (s *stream) Recv() (*mpb.GenerateResponse, error) {
	if s.done {
		return nil, io.EOF
	}
	s.done = true
	return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: s.text}}, nil
}
func (w *world) OpenWork(context.Context, *corepb.OpenWorkRequest, ...grpc.CallOption) (*corepb.OpenWorkResponse, error) {
	token, err := authz.Issue(w.key, w.firm, w.asha, time.Now())
	return &corepb.OpenWorkResponse{Scope: token, MatterId: w.matter.String()}, err
}
func (w matters) StartWork(_ context.Context, in *corepb.StartWorkRequest, _ ...grpc.CallOption) (*corepb.StartWorkResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.started = append(w.started, in.Kind)
	return &corepb.StartWorkResponse{}, nil
}
func (w matters) ListReadyFiles(context.Context, *corepb.ListReadyFilesRequest, ...grpc.CallOption) (*corepb.ListReadyFilesResponse, error) {
	return &corepb.ListReadyFilesResponse{Files: w.docs}, nil
}
func (w search) ListPassages(_ context.Context, in *spb.ListPassagesRequest, _ ...grpc.CallOption) (*spb.ListPassagesResponse, error) {
	out := &spb.ListPassagesResponse{}
	for i, text := range w.text[in.FileId] {
		if len(out.Passages) < int(in.Limit) {
			out.Passages = append(out.Passages, &spb.Passage{Id: uuid.NewSHA1(w.matter, []byte(in.FileId+text)).String(), Ordinal: int32(i), Page: int32(i + 1), Text: text})
		}
	}
	return out, nil
}
func (m model) Generate(_ context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	switch in.Job {
	case "claim_support":
		if strings.Contains(in.Turns[0].Text, "invented") {
			return &stream{text: `{"verdict":"not_supported","answers_question":true}`}, nil
		}
		return &stream{text: `{"verdict":"supported","answers_question":true}`}, nil
	case "scope_check":
		return &stream{text: `{"decision":"legal"}`}, nil
	}
	return &stream{text: m.reply}, nil
}

func TestFilesOfEveryKindAndTimeAreChosen(t *testing.T) {
	file := func(id, kind, date string) *corepb.ReadyFile {
		return &corepb.ReadyFile{Id: id, Type: kind, Date: date}
	}
	files := []*corepb.ReadyFile{file("agreement", "contract", "2020-01-09"), file("undated", "", "")}
	for _, day := range []string{"1", "2", "3", "4", "5", "6"} {
		files = append(files, file("letter"+day, "correspondence", "2026-03-0"+day))
	}
	ids := func(most int) string {
		var out []string
		for _, f := range chosen(files, most) {
			out = append(out, f.Id)
		}
		return strings.Join(out, " ")
	}
	for most, want := range map[int]string{
		1: "letter6", 3: "letter6 agreement undated", 5: "letter6 letter5 letter1 agreement undated",
		8: "letter6 letter5 letter4 letter3 letter2 letter1 agreement undated",
	} {
		if got := ids(most); got != want {
			t.Errorf("of %d: %s, want %s", most, got, want)
		}
	}
	if files[0].Id != "agreement" {
		t.Error("the list it was given was changed")
	}
}

func TestTheSummaryQuotesTheFilesAndLeavesOutWhatIsNotThere(t *testing.T) {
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
	t.Cleanup(func() { admin.Close(ctx) })
	sql := func(q string, a ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	public, key, _ := ed25519.GenerateKey(nil)
	w := &world{t: t, admin: admin, key: key, firm: uuid.New(), asha: uuid.New(), matter: uuid.New(), text: map[string][]string{}}
	notice, reply := uuid.NewString(), uuid.NewString()
	w.docs = []*corepb.ReadyFile{{Id: notice, Name: "notice.pdf", Pages: 1}, {Id: reply, Name: "reply.pdf", Pages: 1}}
	w.text[notice] = []string{"Example Pumps Private Limited demands Rs. 4,86,000 from Sample Mills for forty mechanical seals delivered on 20 January 2025."}
	w.text[reply] = []string{"Sample Mills says that the seals arrived damaged and refuses to pay the amount demanded."}
	w.reply = `{"paragraphs":[{"text":"Example Pumps demands Rs. 4,86,000 from Sample Mills for forty mechanical seals.","sources":["S2"],"quote":"demands Rs. 4,86,000 from Sample Mills"},` +
		`{"text":"Sample Mills refuses to pay because the seals arrived damaged.","sources":["S1"],"quote":"the seals arrived damaged and refuses to pay"},` +
		`{"text":"An invented hearing is fixed for March.","sources":["S1"],"quote":"refuses to pay the amount demanded"}]}`
	brief, err := recipes.LoadBrief()
	if err != nil {
		t.Fatal(err)
	}
	known, err := recipes.Load()
	if err != nil {
		t.Fatal(err)
	}
	found, err := recipes.LoadProblems()
	if err != nil {
		t.Fatal(err)
	}
	together, err := recipes.LoadRelations()
	if err != nil {
		t.Fatal(err)
	}
	a := &Activities{Base: job.Base{DB: db, Work: w, Public: public}, Matters: matters{world: w}, Files: search{world: w}, Models: model{world: w},
		Recipe: brief, Chronology: known["chronology"], Problems: found, Relations: together}
	client := uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'asha@example.test')", w.asha, w.firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, w.firm, w.asha)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", w.matter, w.firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", w.firm, w.matter, w.asha)

	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(a, activity.RegisterOptions{Name: Prefix})
	step := func(out any, name string, args ...any) {
		t.Helper()
		v, err := env.ExecuteActivity(Prefix+name, args...)
		if err == nil && out != nil {
			err = v.Get(out)
		}
		if err != nil {
			t.Fatal(name, err)
		}
	}
	work := uuid.NewString()
	var r, again Round
	step(&r, "Start", work, false)
	step(&again, "Start", work, false)
	if again != r {
		t.Errorf("starting again gave other runs: %v", again)
	}
	var runs, problemRuns, relationRuns int
	if err := admin.QueryRow(ctx, `SELECT (SELECT count(*) FROM agents.chronology_runs WHERE id=$1 AND NOT ask_first), (SELECT count(*) FROM agents.problem_runs WHERE id=$2), (SELECT count(*) FROM agents.relation_runs WHERE id=$3)`, r.Chronology, r.Problems, r.Relations).Scan(&runs, &problemRuns, &relationRuns); err != nil || runs != 1 || problemRuns != 1 || relationRuns != 1 {
		t.Errorf("runs %d %d %d %v", runs, problemRuns, relationRuns, err)
	}
	if strings.Join(w.started, " ") != "relations dates problems relations dates problems" {
		t.Errorf("work started: %v", w.started)
	}
	step(nil, "Summarize", work)
	step(nil, "Finish", work, "done")
	var raw []byte
	var removed int
	var status string
	if err := admin.QueryRow(ctx, `SELECT paragraphs, removed, status FROM agents.briefs WHERE id=$1`, work).Scan(&raw, &removed, &status); err != nil {
		t.Fatal(err)
	}
	var said []Paragraph
	if err := json.Unmarshal(raw, &said); err != nil {
		t.Fatal(err)
	}
	if len(said) != 2 || removed != 1 || status != "done" {
		t.Fatalf("kept %d, removed %d, %s: %s", len(said), removed, status, raw)
	}
	// Newest file first: the reply is S1.
	if said[0].Sources[0].FileID != notice || said[1].Sources[0].FileID != reply || said[0].Sources[0].Title != "notice.pdf" || said[0].Sources[0].Page != 1 {
		t.Errorf("sources: %s", raw)
	}
	if strings.Contains(string(raw), "invented") {
		t.Error("a claim the files do not back was kept")
	}
}
