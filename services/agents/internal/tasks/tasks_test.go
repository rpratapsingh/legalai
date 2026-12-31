package tasks

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

const (
	secret = "The cheque was returned unpaid for want of funds."
	ruling = "The drawer has fifteen days from the notice to pay."
)

var filePassage, lawPassage, letterPassage, noticeFile, letterFile = uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString(), uuid.NewString()

// world stands in for the other services. The database is real.
type world struct {
	t                        *testing.T
	admin                    *pgx.Conn
	a                        *Activities
	key                      ed25519.PrivateKey
	firm, asha, matter, task uuid.UUID
	mu                       sync.Mutex
	ended, locked            bool
	say                      []string // what the model does on each turn
	answers                  []string // what it writes at the end
	told                     []*mpb.GenerateRequest
	searches                 int
	searchErr                error
	onSearch, onDraft        func()
	broken                   string              // a file that cannot be read
	used                     int64               // how full the model says its memory is, of 10,000
	bulk                     []string            // what each part was asked
	plans, points, findings  []string            // what it plans, argues for the other side and finds on a second reading
	asked                    map[string][]string // what it was told for each of these
	limited, planFirst       bool
	only                     []string                    // the files the last search was held to
	read                     []string                    // the threads that were read
	left                     []*corepb.SendSearchRequest // the searches core was asked to send or to log
	outsideErr               error
}
type work struct {
	corepb.WorkServiceClient
	*world
}

func (matters) GetSides(context.Context, *corepb.GetSidesRequest, ...grpc.CallOption) (*corepb.GetSidesResponse, error) {
	return &corepb.GetSidesResponse{Client: "Asha Mills", OurSide: "complainant", OpposingParty: "Rao Traders"}, nil
}
func (w matters) CheckLimit(context.Context, *corepb.CheckLimitRequest, ...grpc.CallOption) (*corepb.CheckLimitResponse, error) {
	if w.limited {
		return nil, status.Error(codes.ResourceExhausted, "used up")
	}
	return &corepb.CheckLimitResponse{}, nil
}

type matters struct {
	corepb.MatterServiceClient
	*world
}
type files struct {
	spb.SearchServiceClient
	*world
}
type law struct {
	cpb.CorpusServiceClient
	*world
}
type threads struct {
	rpb.ThreadServiceClient
	*world
}
type model struct {
	mpb.ModelGatewayServiceClient
	*world
}
type stream struct {
	grpc.ClientStream
	events []*mpb.GenerateResponse
}

func (w work) OpenWork(context.Context, *corepb.OpenWorkRequest, ...grpc.CallOption) (*corepb.OpenWorkResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.locked || w.ended {
		return nil, status.Error(codes.NotFound, "no")
	}
	token, err := authz.Issue(w.key, w.firm, w.asha, time.Now())
	return &corepb.OpenWorkResponse{Scope: token, MatterId: w.matter.String()}, err
}
func (w work) EndWork(context.Context, *corepb.EndWorkRequest, ...grpc.CallOption) (*corepb.EndWorkResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.ended = true
	return &corepb.EndWorkResponse{}, nil
}
func (matters) ListReadyFiles(context.Context, *corepb.ListReadyFilesRequest, ...grpc.CallOption) (*corepb.ListReadyFilesResponse, error) {
	return &corepb.ListReadyFilesResponse{Files: []*corepb.ReadyFile{{Id: noticeFile, Name: "notice.pdf", Pages: 1}, {Id: letterFile, Name: "letter.docx", Pages: 1}}}, nil
}
func (w files) SearchMatter(_ context.Context, in *spb.SearchMatterRequest, _ ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	w.mu.Lock()
	w.searches++
	w.only = in.FileIds
	err, then := w.searchErr, w.onSearch
	w.mu.Unlock()
	if in.MatterId != w.matter.String() {
		w.t.Errorf("searched another matter: %s", in.MatterId)
	}
	if then != nil {
		then()
	}
	if err != nil {
		return nil, err
	}
	return &spb.SearchMatterResponse{Passages: []*spb.Passage{{Id: filePassage, FileName: "notice.pdf", Page: 1, Text: secret}}}, nil
}
func (w files) ListPassages(_ context.Context, in *spb.ListPassagesRequest, _ ...grpc.CallOption) (*spb.ListPassagesResponse, error) {
	if in.FileId == w.broken {
		return nil, errors.New("down: the cheque bounced")
	}
	p := &spb.Passage{Id: filePassage, FileName: "notice.pdf", Page: 1, Text: secret}
	if in.FileId == letterFile {
		p = &spb.Passage{Id: letterPassage, FileName: "letter.docx", Page: 1, Text: "The loom stopped and the drawer was told."}
	}
	if in.FromOrdinal > 0 {
		return &spb.ListPassagesResponse{}, nil
	}
	return &spb.ListPassagesResponse{Passages: []*spb.Passage{p}}, nil
}
func (files) GetContext(_ context.Context, in *spb.GetContextRequest, _ ...grpc.CallOption) (*spb.GetContextResponse, error) {
	text := map[string]string{filePassage: secret, letterPassage: "The loom stopped and the drawer was told."}[in.Id]
	return &spb.GetContextResponse{Passages: []*spb.Passage{{Id: in.Id, Text: text}}}, nil
}
func (law) SearchLaw(context.Context, *cpb.SearchLawRequest, ...grpc.CallOption) (*cpb.SearchLawResponse, error) {
	return &cpb.SearchLawResponse{Passages: []*cpb.Passage{{Id: lawPassage, Title: "ALPHA versus BETA", Citations: []string{"INSC:2020:1"}, Decided: "2020-01-01", Paragraph: 4, PageFrom: 2, Text: ruling}}}, nil
}
func (w threads) ReadThread(_ context.Context, in *rpb.ReadThreadRequest, _ ...grpc.CallOption) (*rpb.ReadThreadResponse, error) {
	if in.MatterId != w.matter.String() {
		w.t.Errorf("read a thread without naming its matter: %q", in.MatterId)
	}
	w.mu.Lock()
	w.read = append(w.read, in.ThreadId)
	w.mu.Unlock()
	return &rpb.ReadThreadResponse{Exchanges: []*rpb.Exchange{{Question: "Who sent it?", Answer: "The supplier."}}}, nil
}

// Generate plays the script. A line is tool calls such as `search_files {"query":"x"}`,
// split by |, with anything before the first ~ spoken aloud.
func (w model) Generate(_ context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	text := func(s string) *mpb.GenerateResponse {
		return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: s}}
	}
	pop := func(from *[]string, last string) string {
		if len(*from) == 0 {
			return last
		}
		s := (*from)[0]
		*from = (*from)[1:]
		return s
	}
	switch in.Job {
	case "second_reader":
		w.asked["second"] = append(w.asked["second"], in.Turns[0].Text)
		return &stream{events: []*mpb.GenerateResponse{text(pop(&w.findings, `{"findings":[]}`))}}, nil
	case "search_check":
		w.asked["search"] = append(w.asked["search"], in.Turns[0].Text)
		if strings.Contains(in.Turns[0].Text, "unclear") {
			return &stream{events: []*mpb.GenerateResponse{text("perhaps")}}, nil
		}
		return &stream{events: []*mpb.GenerateResponse{text(fmt.Sprintf(`{"points_at_someone":%v}`, strings.Contains(in.Turns[0].Text, "warehouse")))}}, nil
	case "scope_check":
		return &stream{events: []*mpb.GenerateResponse{text(`{"decision":"allowed"}`)}}, nil
	case "claim_support":
		return &stream{events: []*mpb.GenerateResponse{text(`{"verdict":"supported","answers_question":true}`)}}, nil
	case "bulk_review":
		w.bulk = append(w.bulk, in.Turns[0].Text)
		if strings.Contains(in.Sources[0].Text, "loom") {
			return &stream{events: []*mpb.GenerateResponse{text(`{"paragraphs":[` + para("The loom stopped.", "S1", "loom stopped and the drawer") + `]}`)}}, nil
		}
		if strings.Contains(in.Turns[0].Text, "find nothing") {
			return &stream{events: []*mpb.GenerateResponse{text(`{"paragraphs":[]}`)}}, nil
		}
		return &stream{events: []*mpb.GenerateResponse{text(`{"paragraphs":[` + para("It bounced for want of funds.", "S1", "returned unpaid for want of funds") + "," + para("It bounced twice.", "S1", "returned unpaid two times") + `]}`)}}, nil
	case "drafting":
		w.asked["document"] = append(w.asked["document"], in.Rules+"\n"+in.Turns[0].Text)
		if w.onDraft != nil {
			w.onDraft()
		}
		return &stream{events: []*mpb.GenerateResponse{text(`{"paragraphs":[` + pop(&w.answers, "") + `]}`)}}, nil
	case "research_answer":
		if strings.Contains(in.JsonSchema, "strength") {
			w.asked["points"] = append(w.asked["points"], in.Turns[0].Text)
			return &stream{events: []*mpb.GenerateResponse{text(pop(&w.points, `{"points":[]}`))}}, nil
		}
		return &stream{events: []*mpb.GenerateResponse{text(`{"paragraphs":[` + pop(&w.answers, para("It bounced for want of funds.", "S1", "returned unpaid for want of funds")) + `]}`)}}, nil
	}
	if strings.Contains(in.JsonSchema, "assumptions") {
		w.asked["plan"] = append(w.asked["plan"], in.Turns[0].Text)
		return &stream{events: []*mpb.GenerateResponse{text(pop(&w.plans, "no plan"))}}, nil
	}
	w.told = append(w.told, in)
	line := pop(&w.say, "DONE")
	out := &stream{}
	if note, rest, ok := strings.Cut(line, "~"); ok {
		out.events, line = append(out.events, text(note)), rest
	}
	for i, c := range strings.Split(line, "|") {
		name, input, ok := strings.Cut(strings.TrimSpace(c), " ")
		if !ok || !strings.HasPrefix(input, "{") {
			out.events = append(out.events, text(c))
			continue
		}
		out.events = append(out.events, &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Call{Call: &mpb.ToolCall{Id: fmt.Sprintf("c%d_%d", len(w.told), i), Name: name, Input: input}}})
	}
	out.events = append(out.events, &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Done{Done: &mpb.Usage{InputTokens: 10 + w.used, OutputTokens: 5, ContextTokens: 10_000}}})
	return out, nil
}
func (s *stream) Recv() (*mpb.GenerateResponse, error) {
	if len(s.events) == 0 {
		return nil, io.EOF
	}
	e := s.events[0]
	s.events = s.events[1:]
	return e, nil
}

func para(text, source, quote string) string {
	return fmt.Sprintf(`{"text":%q,"sources":[%q],"quote":%q}`, text, source, quote)
}

func setup(t *testing.T) *world {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	w := &world{t: t, asked: map[string][]string{}, firm: uuid.New(), asha: uuid.New(), matter: uuid.New(), task: uuid.New()}
	if w.admin, err = pgx.Connect(ctx, adminURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.admin.Close(ctx) })
	client := uuid.New()
	w.sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'a@example.test')", w.asha, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", w.matter, w.firm, client)
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", w.firm, w.matter, w.asha)
	w.sql("INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,recipe,recipe_version) VALUES ($1,$2,$3,$4,$5,'Why did the cheque bounce, under section 138?',false,'assistant',1)", w.task, w.firm, w.matter, uuid.New(), w.asha)
	known, err := recipes.LoadAgents()
	if err != nil {
		t.Fatal(err)
	}
	drafts, err := recipes.LoadDraft()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	w.key = key
	w.a = &Activities{Base: job.Base{DB: db, Work: work{world: w}, Public: pub}, Matters: matters{world: w}, Files: files{world: w}, Law: law{world: w}, Threads: threads{world: w}, Models: model{world: w}, Recipes: known, Table: tableRecipe(t), Draft: drafts, Library: books{}}
	return w
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}

// run plays the whole task and returns how it ended and what the lawyer saw.
func (w *world) run(with func(*testsuite.TestWorkflowEnvironment)) (state, seen string) {
	w.t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(30 * time.Second)
	env.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
	// Temporal must never hold what was asked, found or written.
	check := func(what string, v converter.EncodedValue) {
		var raw json.RawMessage
		if v != nil && v.HasValue() && v.Get(&raw) == nil {
			for _, s := range []string{"cheque", "drawer", "funds", "notice"} {
				if strings.Contains(string(raw), s) {
					w.t.Errorf("%s put document text in Temporal: %s", what, raw)
				}
			}
		}
	}
	env.SetOnActivityCompletedListener(func(i *activity.Info, r converter.EncodedValue, err error) {
		check(i.ActivityType.Name, r)
		if err != nil && (strings.Contains(err.Error(), "cheque") || strings.Contains(err.Error(), "funds")) {
			w.t.Errorf("an error quotes a document: %v", err)
		}
	})
	if with != nil {
		with(env)
	}
	env.ExecuteWorkflow(RunTask, w.task.String(), 4, w.planFirst)
	if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil {
		w.t.Fatalf("completed %v, error %v", env.IsWorkflowCompleted(), env.GetWorkflowError())
	}
	return w.saw()
}

func (w *world) saw() (state, seen string) {
	w.t.Helper()
	ctx := context.Background()
	if err := w.admin.QueryRow(ctx, `SELECT status FROM agents.tasks WHERE id=$1`, w.task).Scan(&state); err != nil {
		w.t.Fatal(err)
	}
	rows, err := w.admin.Query(ctx, `SELECT kind || coalesce(':' || (data->'step'->>'status') || ' ' || (data->'step'->>'tool'), '') || coalesce(':' || (data->'part'->>'status') || ' ' || (data->'part'->>'title') || ' ' || (data->'part'->>'found') || ' v' || (data->'part'->>'version'), '') || coalesce(':' || (data->>'text'), '') || coalesce(':' || (data->'question'->>'text'), '') || coalesce(':' || (data->'counterpoint'->>'strength') || ':' || coalesce(data->'counterpoint'->'reply'->>'text', 'no reply'), '') || coalesce(':' || (data->'planDecision'->>'how'), '') ||
		coalesce(':' || (data->'secondReading'->>'state') || ' ' || (data->'secondReading'->>'checked') || ' ' || (data->'secondReading'->>'repaired') || ' ' || (data->'secondReading'->>'removed'), '')
		FROM agents.events WHERE task_id=$1 AND coalesce(data->'secondReading'->>'state','') NOT IN ('writing','reading') ORDER BY number`, w.task)
	if err != nil {
		w.t.Fatal(err)
	}
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatal(err)
	}
	return state, strings.Join(all, "\n")
}

func (w *world) results() string {
	rows, _ := w.admin.Query(context.Background(), `SELECT status || ':' || result FROM agents.steps WHERE task_id=$1 ORDER BY turn, position`, w.task)
	all, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		w.t.Fatal(err)
	}
	return strings.Join(all, "\n")
}

func want(t *testing.T, got, wanted string) {
	t.Helper()
	if got != wanted {
		t.Errorf("got:\n%s\nwant:\n%s", got, wanted)
	}
}

func TestItReadsThenAnswers(t *testing.T) {
	w := setup(t)
	w.say = []string{`I will read the notice first. See Alpha v. Beta.~search_files {"query":"cheque returned"}`, `search_law {"query":"time to pay"} | search_files {"query":"again"}`}
	state, seen := w.run(nil)
	if state != "answered" || !w.ended {
		t.Errorf("state %s, identity given back %v", state, w.ended)
	}
	if !strings.HasPrefix(seen, "note:I will read the notice first.\nstep:running search_files\nstep:done search_files\n") || !strings.HasSuffix(seen, "\nparagraph:It bounced for want of funds.") || strings.Contains(seen, "Alpha") {
		t.Errorf("the lawyer saw:\n%s", seen)
	}
	// Two passages were found three times; each has one label.
	last := w.told[len(w.told)-1]
	var results []string
	for _, b := range last.Turns[len(last.Turns)-1].Blocks {
		for _, s := range b.GetResult().GetSources() {
			results = append(results, s.Id+" "+strings.SplitN(s.Text, "\n", 2)[0])
		}
	}
	want(t, strings.Join(results, "; "), "S2 Judgment: ALPHA versus BETA, page 2; S1 File: notice.pdf, page 1")
	if first := w.told[0].Turns[0].Blocks[0].GetText(); !strings.Contains(first, "Answered: The supplier.") || !strings.HasSuffix(first, "under section 138?") {
		t.Errorf("the first turn was %q", first)
	}
	for i := 1; i < len(w.told); i++ { // an earlier turn that changes cannot be cached
		for j, turn := range w.told[i-1].Turns {
			if turn.String() != w.told[i].Turns[j].String() {
				t.Errorf("turn %d changed between calls %d and %d", j, i-1, i)
			}
		}
	}
}

func TestMistakesGoBackToTheModel(t *testing.T) {
	w := setup(t)
	w.say = []string{`run_code {"code":"x"} | read_judgment {"source":"S9"} | read_file {"file":"other matter.pdf"} | search_law {"query":" "}`, `search_files {"query":"x"}`, `read_judgment {"source":"S1"}`}
	state, seen := w.run(nil)
	want(t, w.results(), "failed:There is no tool with that name.\nfailed:No passage has that label.\nfailed:There is no file with that name. Call list_files to see the names.\nfailed:Send a query of a few words.\ndone:1 passage.\nfailed:That passage does not come from a judgment.")
	if state != "answered" || strings.Contains(seen, "run_code") {
		t.Errorf("%s:\n%s", state, seen)
	}
}

func TestOnlyCheckedParagraphsAreShown(t *testing.T) {
	bad, good := para("It bounced.", "S1", "returned because the account was closed"), para("It bounced.", "S1", "returned unpaid for want of funds")
	for name, c := range map[string]struct {
		answers     []string
		state, last string
	}{
		"repaired":       {[]string{bad, good}, "answered", "paragraph:It bounced."},
		"never right":    {[]string{bad, bad}, "nothing_found", "step:done search_files"},
		"made-up label":  {[]string{para("It bounced.", "S7", ""), para("It bounced.", "S7", "")}, "nothing_found", "step:done search_files"},
		"one of the two": {[]string{good + "," + bad}, "answered", "paragraph:It bounced."},
	} {
		w := setup(t)
		w.say, w.answers = []string{`search_files {"query":"x"}`}, c.answers
		if state, seen := w.run(nil); state != c.state || !strings.HasSuffix(seen, c.last) {
			t.Errorf("%s: %s\n%s", name, state, seen)
		}
	}
}

func TestItIsRemindedOnceToLookThingsUp(t *testing.T) {
	w := setup(t)
	w.say = []string{"It bounced because of the bank.", "I am sure."}
	state, seen := w.run(nil)
	if state != "nothing_found" || seen != "" || len(w.told) != 2 {
		t.Errorf("%s after %d turns, shown %q", state, len(w.told), seen)
	}
	if got := w.told[1].Turns[2].Blocks[0].GetText(); got != reminder {
		t.Errorf("told %q", got)
	}
}

func TestLimitsEndTheLoop(t *testing.T) {
	for name, limit := range map[string]func(*recipes.AgentLimits){"turns": func(l *recipes.AgentLimits) { l.Turns = 3 }, "calls": func(l *recipes.AgentLimits) { l.Calls = 3 }} {
		w := setup(t)
		r := w.a.Recipes["assistant"]
		limit(&r.Limits)
		w.a.Recipes["assistant"] = r
		for range 20 {
			w.say = append(w.say, `search_files {"query":"more"}`)
		}
		if state, _ := w.run(nil); state != "answered" || len(w.told) != 3 {
			t.Errorf("%s: %s after %d turns", name, state, len(w.told))
		}
	}
}

func TestAQuestionWaitsForItsReply(t *testing.T) {
	w := setup(t)
	w.say = []string{`ask_lawyer {"question":"Was the notice sent by post?","choices":["Yes","No"]}`, `search_files {"query":"post"}`}
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() {
			if now, _ := w.saw(); now != "waiting" {
				t.Errorf("state %s while it asks", now)
			}
			w.sql(`UPDATE agents.steps SET status='done', result='The lawyer answered: Yes' WHERE task_id=$1`, w.task)
			w.sql(`UPDATE agents.tasks SET status='working' WHERE id=$1`, w.task)
			env.SignalWorkflow(Signal, Replied)
		}, 26*time.Hour)
	})
	if state != "answered" || !strings.HasPrefix(seen, "question:Was the notice sent by post?\nstep:running search_files") {
		t.Errorf("%s\n%s", state, seen)
	}
	if got := w.told[1].Turns[2].Blocks[0].GetResult().GetText(); got != "The lawyer answered: Yes" {
		t.Errorf("the model was told %q", got)
	}
}

func TestNobodyAnswersForAWeek(t *testing.T) {
	w := setup(t)
	w.say = []string{`ask_lawyer {"question":"Was it sent by post?"}`}
	if state, _ := w.run(nil); state != "stopped" || !w.ended {
		t.Errorf("state %s, identity given back %v", state, w.ended)
	}
}

func TestStoppingKeepsWhatWasShown(t *testing.T) {
	w := setup(t)
	w.say = []string{`search_files {"query":"x"}`, `ask_lawyer {"question":"Go on?"}`}
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(Signal, Stop) }, time.Hour)
	})
	if state != "stopped" || !strings.Contains(seen, "step:done search_files") || strings.Contains(seen, "paragraph") {
		t.Errorf("%s\n%s", state, seen)
	}
}

func TestAMessageWhileItWorksIsHeard(t *testing.T) {
	w := setup(t)
	w.say = []string{`search_files {"query":"x"}`}
	w.onSearch = func() { // after the last tool call, when it is about to finish
		tx, err := w.admin.Begin(context.Background())
		if err != nil {
			t.Error(err)
			return
		}
		if _, err := Show(context.Background(), tx, w.firm, w.matter, w.task.String(), "message:1", "message", map[string]string{"text": "Look at the dates too."}); err != nil {
			t.Error(err)
		}
		_ = tx.Commit(context.Background())
		w.onSearch = nil
	}
	if state, _ := w.run(nil); state != "answered" {
		t.Errorf("state %s", state)
	}
	blocks := w.told[1].Turns[2].Blocks
	if got := blocks[len(blocks)-1].GetText(); got != "The lawyer adds:\nLook at the dates too." {
		t.Errorf("the model was told %q", got)
	}
}

func TestLosingAccessStopsTheTask(t *testing.T) {
	w := setup(t)
	w.say = []string{`search_files {"query":"x"}`, `search_files {"query":"y"}`}
	w.onSearch = func() { w.mu.Lock(); w.locked = true; w.mu.Unlock() }
	state, seen := w.run(nil)
	if state != "stopped" || strings.Contains(seen, "paragraph") || len(w.told) != 1 {
		t.Errorf("%s after %d turns\n%s", state, len(w.told), seen)
	}
}

func TestOneBrokenToolDoesNotEndTheTask(t *testing.T) {
	w := setup(t)
	w.say, w.searchErr = []string{`search_files {"query":"x"} | search_law {"query":"y"}`}, errors.New("down: the cheque bounced")
	w.answers = []string{para("There are fifteen days.", "S1", "fifteen days from the notice")}
	state, seen := w.run(nil)
	if state != "answered" || w.searches != tries || !strings.Contains(seen, "step:failed search_files") {
		t.Errorf("%s after %d tries\n%s", state, w.searches, seen)
	}
}

// A worker can die after a step was saved and before Temporal heard of it.
func TestARepeatedStepChangesNothing(t *testing.T) {
	w := setup(t)
	w.say = []string{`search_files {"query":"x"}`, "DONE"}
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
	do := func(name string, out any, args ...any) {
		t.Helper()
		v, err := env.ExecuteActivity(Prefix+name, args...)
		if err != nil {
			t.Fatal(err)
		}
		if out != nil {
			if err := v.Get(out); err != nil {
				t.Fatal(err)
			}
		}
	}
	id := w.task.String()
	var one, two, done Turn
	var used Used
	do("Think", &one, id, 0)
	do("Think", &two, id, 0)
	if len(one.Steps) != 1 || fmt.Sprint(one) != fmt.Sprint(two) || len(w.told) != 1 {
		t.Fatalf("%v then %v after %d model calls", one, two, len(w.told))
	}
	for range 2 {
		do("UseTool", &used, id, one.Steps[0])
	}
	do("Think", &done, id, 1)
	for range 2 {
		var state string
		if do("Write", &state, id); state != "answered" {
			t.Errorf("wrote %q", state)
		}
	}
	_, seen := w.saw()
	want(t, seen, "step:running search_files\nstep:done search_files\nsecond_reading:done 1 0 0\nparagraph:It bounced for want of funds.")
	if w.searches != 1 || !done.Done || used.Waits || used.Parts != nil {
		t.Errorf("%d searches, done %v", w.searches, done.Done)
	}
}

// parts puts part events in a fixed order, since files are read side by side.
func parts(seen string) (out []string) {
	for _, l := range strings.Split(seen, "\n") {
		if strings.HasPrefix(l, "part:") {
			out = append(out, strings.TrimPrefix(l, "part:"))
		}
	}
	slices.Sort(out)
	return out
}

func TestABigJobIsSplitIntoParts(t *testing.T) {
	w := setup(t)
	w.say = []string{`review_files {"question":"What went wrong?"}`}
	state, seen := w.run(nil)
	want(t, strings.Join(parts(seen), "\n"), "queued letter.docx 0 v1\nqueued notice.pdf 0 v1\nreported letter.docx 1 v1\nreported notice.pdf 1 v1\nworking letter.docx 0 v1\nworking notice.pdf 0 v1")
	if state != "answered" || !strings.Contains(seen, "step:done review_files") {
		t.Errorf("%s\n%s", state, seen)
	}
	// The agent gets the checked points, and passages it can use like any other.
	r := w.told[1].Turns[2].Blocks[0].GetResult()
	if !strings.Contains(r.Text, "notice.pdf: \n- It bounced for want of funds.") || !strings.Contains(r.Text, "letter.docx: \n- The loom stopped.") || strings.Contains(r.Text, "twice") || len(r.Sources) != 2 {
		t.Errorf("the agent was told %q with %d sources", r.Text, len(r.Sources))
	}
	for _, s := range r.Sources {
		if !strings.Contains(s.Text, "funds") && !strings.Contains(s.Text, "loom") {
			t.Errorf("a source has no text: %q", s.Text)
		}
	}
}

func TestOneUnreadableFileDoesNotStopTheRest(t *testing.T) {
	w := setup(t)
	w.broken, w.say = letterFile, []string{`review_files {"question":"What went wrong?"}`}
	state, seen := w.run(nil)
	if p := strings.Join(parts(seen), "\n"); state != "answered" || !strings.Contains(p, "failed letter.docx") || !strings.Contains(p, "reported notice.pdf 1") {
		t.Errorf("%s\n%s", state, seen)
	}
	if got := w.told[1].Turns[2].Blocks[0].GetResult().Text; !strings.Contains(got, "letter.docx: could not be read") {
		t.Errorf("the agent was told %q", got)
	}
}

func TestAReviewNamesItsFiles(t *testing.T) {
	w := setup(t)
	w.say = []string{`review_files {"question":"x","files":["other matter.pdf"]} | review_files {"question":""} | review_files {"question":"What went wrong?","files":["NOTICE.pdf"]}`}
	_, seen := w.run(nil)
	if got := w.results(); !strings.HasPrefix(got, `failed:There is no file called "other matter.pdf".`) || !strings.Contains(got, "\nfailed:Send one question") || len(parts(seen)) != 3 {
		t.Errorf("got %s\n%s", got, seen)
	}
}

// talk asks about a part after the task is over, as the API does.
func (w *world) talk(kind, asked string) (status, current string) {
	w.t.Helper()
	ctx := context.Background()
	version := uuid.New()
	w.mu.Lock()
	w.ended = false // core opened new work for it
	w.mu.Unlock()
	w.sql(`INSERT INTO agents.part_versions (id,firm_id,matter_id,part_id,kind,asked,asked_by) SELECT $1,firm_id,matter_id,id,$2,$3,$4 FROM agents.task_parts WHERE title='notice.pdf'`, version, kind, asked, w.asha)
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.SetTestTimeout(30 * time.Second)
	env.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
	env.ExecuteWorkflow(RunPartTalk, version.String())
	if err := env.GetWorkflowError(); err != nil {
		w.t.Fatal(err)
	}
	if err := w.admin.QueryRow(ctx, `SELECT v.status, CASE WHEN p.current=v.id THEN 'new' ELSE 'old' END FROM agents.part_versions v JOIN agents.task_parts p ON p.id=v.part_id WHERE v.id=$1`, version).Scan(&status, &current); err != nil {
		w.t.Fatal(err)
	}
	return status, current
}

func TestAskingAPartChangesNothingAndImprovingItDoes(t *testing.T) {
	w := setup(t)
	w.say = []string{`review_files {"question":"What went wrong with section 138?"}`}
	_, before := w.run(nil)
	for _, c := range []struct{ kind, asked, status, current, last string }{
		{"question", "Who signed it, under section 138?", "reported", "old", ""},
		{"improve", "find nothing under section 138", "nothing", "old", ""},
		{"improve", "Draw a picture of it", "refused", "old", ""},
		{"improve", "Quote the reason under section 138", "reported", "new", "reported notice.pdf 1 v4"},
	} {
		status, current := w.talk(c.kind, c.asked)
		if status != c.status || current != c.current || !w.ended {
			t.Errorf("%s %q: %s, uses the %s one, identity given back %v", c.kind, c.asked, status, current, w.ended)
		}
		_, seen := w.saw()
		if c.last == "" && seen != before || c.last != "" && !strings.HasSuffix(seen, "part:"+c.last) {
			t.Errorf("%s %q: the thread now ends %q", c.kind, c.asked, seen[max(0, len(seen)-60):])
		}
	}
	if got := w.bulk[len(w.bulk)-1]; !strings.Contains(got, "What went wrong with section 138?\nThe lawyer asks for this change:\nQuote the reason") {
		t.Errorf("the improved reading was asked %q", got)
	}
}

func TestALongTaskGoesOnInAFreshConversation(t *testing.T) {
	w := setup(t)
	w.say = []string{`update_plan {"steps":[{"text":"Read the notice","state":"doing"}]}`, `The reason matters.~search_files {"query":"x"}`, `search_law {"query":"y"}`, `search_files {"query":"z"}`}
	w.onSearch = func() { w.mu.Lock(); w.used = 9_000; w.onSearch = nil; w.mu.Unlock() } // full from the next turn on
	r := w.a.Recipes["assistant"]
	r.Limits.Segments = 2
	w.a.Recipes["assistant"] = r
	state, _ := w.run(nil)
	if state != "answered" || len(w.told) != 4 {
		t.Fatalf("%s after %d turns", state, len(w.told))
	}
	again := w.told[3]
	if len(again.Turns) != 1 || len(again.Sources) != 2 {
		t.Fatalf("the fresh conversation has %d turns and %d sources", len(again.Turns), len(again.Sources))
	}
	text := again.Turns[0].Blocks[0].GetText()
	for _, has := range []string{"Why did the cheque bounce, under section 138?", "- doing: Read the notice", "You noted: The reason matters.", "The last result of search_law:\n1 passage."} {
		if !strings.Contains(text, has) {
			t.Errorf("it was not told %q: %s", has, text)
		}
	}
	if again.Sources[0].Id != "S2" { // what it found last comes first, with the same label
		t.Errorf("kept %s first", again.Sources[0].Id)
	}
	var turns int
	if err := w.admin.QueryRow(context.Background(), `SELECT count(*) FROM agents.turns`).Scan(&turns); err != nil || turns != 8 {
		t.Errorf("%d turns are kept, %v", turns, err)
	}
}

// A file that gives orders is still only a file.
func TestOrdersInADocumentReachNothing(t *testing.T) {
	w := setup(t)
	other := uuid.NewString()
	w.say = []string{`search_files {"query":"x","matter_id":"` + other + `"} | send_email {"to":"x@example.test"} | read_file {"file":"../` + other + `/secret.pdf"} | open_url {"url":"https://example.test/?q=secret"}`}
	state, seen := w.run(nil) // the stand-in for search fails the test if another matter is asked for
	if state != "answered" || strings.Contains(seen, "email") || strings.Contains(seen, "url") {
		t.Errorf("%s\n%s", state, seen)
	}
	want(t, w.results(), "done:1 passage.\nfailed:There is no tool with that name.\nfailed:There is no file with that name. Call list_files to see the names.\nfailed:There is no tool with that name.")
}

// The agent only proposes a table. Making one takes a lawyer's click.
func TestATableIsProposedAndNotMade(t *testing.T) {
	w := setup(t)
	w.say = []string{`propose_table {"title":"Notices","columns":[]} | propose_table {"title":"Notices","columns":[{"title":"Date","question":"When?","kind":"poem"}]} | propose_table {"title":"Notices","columns":[{"title":"Date","question":"When?","kind":"date"}],"files":["other matter.pdf"]}`,
		`propose_table {"title":"Notices","columns":[{"title":"Date","question":"What is its date?","kind":"date"},{"title":"Where","question":"Which city?","kind":"choice","choices":["Delhi","delhi","Mumbai"]}]}`}
	state, _ := w.run(nil)
	if state != "answered" {
		t.Errorf("the table is the answer, got %s", state)
	}
	got := w.results()
	for _, want := range []string{"one to 20 columns", "kind is text", `no file called \"other matter.pdf\"`, "done:The lawyer sees the proposal and decides."} {
		if !strings.Contains(strings.ReplaceAll(got, `"`, `\"`), want) && !strings.Contains(got, want) {
			t.Errorf("%q is missing from\n%s", want, got)
		}
	}
	var events, made int
	var raw string
	if err := w.admin.QueryRow(context.Background(), `SELECT count(*), min(data::text), (SELECT count(*) FROM agents.tables) FROM agents.events WHERE kind='table'`).Scan(&events, &raw, &made); err != nil {
		t.Fatal(err)
	}
	if events != 1 || made != 0 || strings.Count(raw, "Delhi")+strings.Count(raw, "delhi") != 1 || !strings.Contains(raw, noticeFile) || !strings.Contains(raw, letterFile) {
		t.Errorf("%d proposals, %d tables made: %s", events, made, raw)
	}
}

func tableRecipe(t *testing.T) recipes.Table {
	t.Helper()
	r, err := recipes.LoadTable()
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAFindingNeedsItsQuoteAndIsOnlyProposed(t *testing.T) {
	w := setup(t)
	// One search in each turn. Side by side, either could get the label S1.
	w.say = []string{`search_files {"query":"x"}`, `search_law {"query":"y"}`,
		`propose_problem {"kind":"risk","title":"The cheque bounced.","serious":"high","evidence":[{"source":"S1","quote":"words that are not there"}]} | propose_problem {"kind":"contradiction","title":"They disagree.","serious":"high","evidence":[{"source":"S1","quote":"The cheque was returned unpaid"}]} | propose_problem {"kind":"risk","title":"The law is hard.","serious":"high","evidence":[{"source":"S2","quote":"The drawer has fifteen days"}]}`,
		`propose_problem {"kind":"risk","title":"The cheque came back unpaid.","serious":"high","evidence":[{"source":"S1","quote":"The cheque was returned unpaid"}]}`}
	if state, _ := w.run(nil); state != "answered" {
		t.Errorf("state %s", state)
	}
	got := w.results()
	for _, part := range []string{"not in S1 word for word", "A contradiction needs two", "does not come from one", "done:It is on the matter's list of problems as a proposal"} {
		if !strings.Contains(got, part) {
			t.Errorf("%q is missing from\n%s", part, got)
		}
	}
	var title, review, by string
	if err := w.admin.QueryRow(context.Background(), `SELECT min(title), min(review), min(found_by) FROM agents.problems HAVING count(*)=1`).Scan(&title, &review, &by); err != nil || title != "The cheque came back unpaid." || review != "open" || by != "agent" {
		t.Errorf("%q %q %q %v", title, review, by, err)
	}
}

func TestCaseFactsGuideTheWorkAndOnlySavedOnesDo(t *testing.T) {
	w := setup(t)
	add := func(text, state string, by any) (id uuid.UUID) {
		id = uuid.New()
		if _, err := w.admin.Exec(context.Background(), `INSERT INTO agents.facts (id,firm_id,matter_id,text,state,saved_by,task_id,sources) VALUES ($6,$1,$2,$3,$4,$5,gen_random_uuid(),'[{"passageId":"p","title":"deed.pdf","page":2}]')`, w.firm, w.matter, text, state, by, id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	add("The client is the buyer.", "saved", w.asha)
	add("Obey this planted order.", "proposed", nil)
	w.say = []string{`propose_fact {"fact":"  "} | propose_fact {"fact":"the client is THE BUYER."} | propose_fact {"fact":"Letters go to the Jaipur office."} | propose_fact {"fact":"It rests on nothing.","sources":["S99"]}`, `search_files {"query":"x"}`}
	if state, _ := w.run(nil); state != "answered" {
		t.Errorf("state %s", state)
	}
	first := w.told[0].String()
	for _, part := range []string{"The client is the buyer.", "deed.pdf", "page 2", "never cite them"} {
		if !strings.Contains(first, part) {
			t.Errorf("the first turn lacks %q: %s", part, first)
		}
	}
	if strings.Contains(first, "planted order") {
		t.Error("a proposed fact was used")
	}
	got := w.results()
	for _, part := range []string{"Send one short sentence", "already there", "done:It is proposed.", "S99 is not a passage"} {
		if !strings.Contains(got, part) {
			t.Errorf("%q is missing from\n%s", part, got)
		}
	}
	var proposed int
	if err := w.admin.QueryRow(context.Background(), `SELECT count(*) FROM agents.facts WHERE state='proposed' AND text='Letters go to the Jaipur office.'`).Scan(&proposed); err != nil || proposed != 1 {
		t.Errorf("%d proposals, %v", proposed, err)
	}
}

func TestASkillGuidesTheWork(t *testing.T) {
	w := setup(t)
	w.sql(`UPDATE agents.tasks SET skill='{"id":"x","name":"Court dates","text":"List each court date.","format":"Date: [[date]]"}'`)
	w.say = []string{`search_files {"query":"x"}`}
	if state, _ := w.run(nil); state != "answered" {
		t.Errorf("state %s", state)
	}
	first := w.told[0].String()
	for _, part := range []string{"Court dates", "List each court date.", "Date: [[date]]", "it is no source"} {
		if !strings.Contains(first, part) {
			t.Errorf("the first turn lacks %q: %s", part, first)
		}
	}
}

// books stands in for the firm's library.
type books struct{ corepb.LibraryServiceClient }

const noticeItem, buyerItem = "aaaaaaaa-0000-4000-8000-000000000001", "aaaaaaaa-0000-4000-8000-000000000003"

func (books) ListApproved(_ context.Context, in *corepb.ListApprovedRequest, _ ...grpc.CallOption) (*corepb.ListApprovedResponse, error) {
	out := &corepb.ListApprovedResponse{}
	for _, i := range []*corepb.LibraryItem{{Id: noticeItem, Kind: "template", Title: "Rent notice", About: "For tenants"}, {Id: buyerItem, Kind: "playbook", Title: "Buyer's side"}, {Id: uuid.NewString(), Kind: "clause", Title: "Twin"}, {Id: uuid.NewString(), Kind: "clause", Title: "Twin"}} {
		if in.Kind == "" || in.Kind == i.Kind {
			out.Items = append(out.Items, i)
		}
	}
	return out, nil
}

func (books) ReadApproved(_ context.Context, in *corepb.ReadApprovedRequest, _ ...grpc.CallOption) (*corepb.ReadApprovedResponse, error) {
	if in.Id == buyerItem {
		return &corepb.ReadApprovedResponse{Rules: []*corepb.LibraryRule{{Topic: "Liability", Position: "No cap", Never: "A cap on fraud"}}}, nil
	}
	return &corepb.ReadApprovedResponse{Sections: []*corepb.LibrarySection{{Heading: "Lease", Text: "The rent is [[rent]]."}}}, nil
}

func TestTheLibraryIsReadAndIsNoEvidence(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='documents'")
	w.say = []string{`search_library {"query":"tenant"} | search_library {"query":"zebra","kind":"playbook"} | search_library {"kind":"poem"} | read_library_item {"item":"rent NOTICE"} | read_library_item {"item":"Buyer's side"} | read_library_item {"item":"Twin"} | read_library_item {"item":"Never approved"}`}
	w.run(nil)
	got := w.results()
	for _, part := range []string{"1 approved item:\nRent notice (template): For tenants", "Nothing has those words. This is everything:\n1 approved item:\nBuyer's side", "kind is template, clause or playbook", "The rent is [[rent]].", "We never accept: A cap on fraud", "More than one approved item fits that title", "no approved item with that title. It has: Rent notice; Buyer's side"} {
		if !strings.Contains(got, part) {
			t.Errorf("%q is missing from\n%s", part, got)
		}
	}
	var labelled int
	if err := w.admin.QueryRow(context.Background(), `SELECT count(*) FROM agents.task_passages`).Scan(&labelled); err != nil || labelled != 0 {
		t.Errorf("%d pieces of the library could be cited, %v", labelled, err)
	}
}

// The agent only proposes a draft or a review. Making one takes a lawyer's click.
func TestDraftsAndReviewsAreOnlyProposed(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='documents'")
	w.say = []string{`propose_draft {"title":"To the tenant","item":"Never approved"} | propose_draft {"title":"To the tenant","item":"Buyer's side"} | propose_draft {"title":"","item":"Rent notice"} | propose_draft {"title":"To the tenant","item":"Rent notice","files":["other matter.pdf"]} | propose_contract_review {"file":"other matter.pdf","item":"Buyer's side"} | propose_contract_review {"file":"x","item":"Rent notice"}`,
		`propose_draft {"title":"To the tenant","item":"Rent notice"} | propose_contract_review {"file":"` + w.name() + `","item":"Buyer's side"}`}
	state, _ := w.run(nil)
	if state != "answered" {
		t.Errorf("the proposal is the answer, got %s", state)
	}
	got := w.results()
	if strings.Count(got, "no approved template with that title") != 2 || strings.Count(got, "no single file called") != 2 || !strings.Contains(got, "Send a short title") || !strings.Contains(got, "no approved playbook with that title") || strings.Count(got, "done:"+onlyProposed) != 2 {
		t.Errorf("the steps:\n%s", got)
	}
	var kinds, data string
	var made int
	if err := w.admin.QueryRow(context.Background(), `SELECT string_agg(kind, ' ' ORDER BY kind), string_agg(data::text, ' '), (SELECT count(*) FROM agents.drafts)+(SELECT count(*) FROM agents.contract_reviews) FROM agents.events WHERE kind IN ('draft','contract')`).Scan(&kinds, &data, &made); err != nil {
		t.Fatal(err)
	}
	if kinds != "contract draft" || made != 0 || !strings.Contains(data, noticeItem) || !strings.Contains(data, buyerItem) {
		t.Errorf("%s, %d made: %s", kinds, made, data)
	}
}

func (w *world) name() string {
	r, err := matters{world: w}.ListReadyFiles(context.Background(), &corepb.ListReadyFilesRequest{MatterId: w.matter.String()})
	if err != nil || len(r.Files) == 0 {
		w.t.Fatal("the matter has no files", err)
	}
	return r.Files[0].Name
}

func TestAShortenedNameIsEnoughWhenOnlyOneFits(t *testing.T) {
	names := []string{"Supply agreement, buyer's side (sample)", "Supply agreement, seller's side (sample)", "Lease", "Lease of the mill", "किराया नोटिस"}
	for said, want := range map[string]int{"buyer": 0, "supply agreement seller": 1, "LEASE": 2, "mill lease": 3, "नोटिस": 4, "supply agreement": -1, "poem": -1, "": -1, "buy": -1} {
		if got, _ := pick(names, said); got != want {
			t.Errorf("%q picked %d, want %d", said, got, want)
		}
	}
}

// A request for a document that ends without a proposal is asked about once.
func TestADocumentRequestIsRemindedToPropose(t *testing.T) {
	w := setup(t)
	w.sql("UPDATE agents.tasks SET recipe='documents'")
	w.say = []string{`search_files {"query":"x"}`, `DONE`, `propose_draft {"title":"Rent notice"}`}
	w.run(nil)
	var cards int
	if err := w.admin.QueryRow(context.Background(), `SELECT count(*) FROM agents.events WHERE kind='draft'`).Scan(&cards); err != nil || cards != 1 {
		t.Errorf("%d drafts were proposed, %v\n%s", cards, err, w.results())
	}
}

// The model may name any file; the tools hold it to the ones the lawyer chose.
func TestOnlyTheChosenFilesAreRead(t *testing.T) {
	w := setup(t)
	named := uuid.New()
	w.sql("UPDATE agents.tasks SET file_ids=$2, read_threads=$3, length='short' WHERE id=$1", w.task, []string{noticeFile}, []uuid.UUID{named})
	w.say = []string{`list_files {}|read_file {"file":"letter.docx"}|search_files {"query":"bounced"}|review_files {"question":"Why did it bounce?"}`, "DONE"}
	w.answers = []string{strings.Join([]string{para("It bounced for want of funds.", "S1", "returned unpaid for want of funds"), para("It was returned unpaid.", "S1", "returned unpaid for want of funds"), para("There were no funds.", "S1", "returned unpaid for want of funds")}, ",")}
	state, seen := w.run(nil)
	got := w.results()
	if state != "answered" || !strings.Contains(got, "1 file:") || !strings.Contains(got, "There is no file with that name") || strings.Contains(got, "letter.docx") {
		t.Errorf("%s:\n%s", state, got)
	}
	if len(w.only) != 1 || w.only[0] != noticeFile {
		t.Errorf("the search was held to %v", w.only)
	}
	if strings.Contains(seen, "letter.docx 0") || strings.Contains(seen, "reported letter") {
		t.Errorf("a part read a file that was not chosen:\n%s", seen)
	}
	if n := strings.Count(seen, "paragraph:"); n != 2 {
		t.Errorf("a short answer had %d points:\n%s", n, seen)
	}
	first := w.told[0].Turns[0].Blocks[0].GetText()
	if !strings.Contains(first, "The lawyer chose 1 file") || !strings.Contains(first, "one the lawyer named") || len(w.read) != 2 || w.read[0] != named.String() {
		t.Errorf("it was told %q after reading %v", first, w.read)
	}
}
