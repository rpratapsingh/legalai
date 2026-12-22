package runs

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type world struct {
	t                       *testing.T
	admin                   *pgx.Conn
	a                       *Activities
	key                     ed25519.PrivateKey
	firm, asha, matter, run uuid.UUID
	ended, locked           bool
	docs                    []*corepb.ReadyFile
	pages                   map[string][]string
	reply                   func(n int) (string, error)
	prompts                 []*mpb.GenerateRequest
}

// The world stands in for the other services.
type work struct {
	corepb.WorkServiceClient
	*world
}
type matters struct {
	corepb.MatterServiceClient
	*world
}
type passages struct {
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
	sent bool
}

func (w work) OpenWork(context.Context, *corepb.OpenWorkRequest, ...grpc.CallOption) (*corepb.OpenWorkResponse, error) {
	if w.locked || w.ended {
		return nil, status.Error(codes.NotFound, "no")
	}
	token, err := authz.Issue(w.key, w.firm, w.asha, time.Now())
	return &corepb.OpenWorkResponse{Scope: token, MatterId: w.matter.String()}, err
}
func (w work) EndWork(context.Context, *corepb.EndWorkRequest, ...grpc.CallOption) (*corepb.EndWorkResponse, error) {
	w.ended = true
	return &corepb.EndWorkResponse{}, nil
}
func (w matters) ListReadyFiles(context.Context, *corepb.ListReadyFilesRequest, ...grpc.CallOption) (*corepb.ListReadyFilesResponse, error) {
	return &corepb.ListReadyFilesResponse{Files: w.docs}, nil
}
func (w passages) ListPassages(_ context.Context, in *spb.ListPassagesRequest, _ ...grpc.CallOption) (*spb.ListPassagesResponse, error) {
	out := &spb.ListPassagesResponse{}
	for i, text := range w.pages[in.FileId] {
		if i >= int(in.FromOrdinal) && len(out.Passages) < int(in.Limit) {
			out.Passages = append(out.Passages, &spb.Passage{Id: uuid.NewSHA1(namespace, fmt.Appendf(nil, "%s%d", in.FileId, i)).String(), FileId: in.FileId, FileName: "letter.pdf", Page: int32(i + 1), Ordinal: int32(i), Text: text})
		}
	}
	return out, nil
}
func (w model) Generate(_ context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	w.prompts = append(w.prompts, in)
	text, err := w.reply(len(in.Sources))
	return &stream{text: text}, err
}
func (s *stream) Recv() (*mpb.GenerateResponse, error) {
	if s.sent {
		return nil, io.EOF
	}
	s.sent = true
	return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: s.text}}, nil
}

func setup(t *testing.T) *world {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_agents", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "agents", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	w := &world{t: t, firm: uuid.New(), asha: uuid.New(), matter: uuid.New(), run: uuid.New(), pages: map[string][]string{}}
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
	w.newRun(false)
	known, err := recipes.Load()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	w.key = key
	w.reply = func(int) (string, error) {
		return `{"dates":[{"id":"D1","kind":"event"},{"id":"D2","kind":"deadline"},{"id":"D3","kind":"reference"},{"id":"D99","kind":"event"}]}`, nil
	}
	w.a = &Activities{DB: db, Work: work{world: w}, Matters: matters{world: w}, Files: passages{world: w}, Models: model{world: w}, Recipes: known, Public: pub}
	return w
}

func (w *world) newRun(ask bool) {
	w.run, w.ended = uuid.New(), false
	w.sql("INSERT INTO agents.chronology_runs (id,firm_id,matter_id,started_by,recipe,recipe_version,ask_first) VALUES ($1,$2,$3,$4,'chronology',1,$5)", w.run, w.firm, w.matter, w.asha, ask)
}
func (w *world) document(pages ...string) string {
	id := uuid.NewString()
	w.pages[id] = pages
	w.docs = append(w.docs, &corepb.ReadyFile{Id: id, Name: "letter.pdf", Pages: int32(len(pages))})
	return id
}
func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}
func (w *world) text(q string, a ...any) (s string) {
	w.t.Helper()
	if err := w.admin.QueryRow(context.Background(), q, a...).Scan(&s); err != nil {
		w.t.Fatal(err)
	}
	return s
}

// do runs one step the way Temporal does.
func do[T any](w *world, step any, args ...any) (out T, err error) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestActivityEnvironment()
	env.RegisterActivity(w.a)
	v, err := env.ExecuteActivity(step, args...)
	if err == nil && v != nil && v.HasValue() {
		err = v.Get(&out)
	}
	return out, err
}
func (w *world) must(err error) {
	w.t.Helper()
	if err != nil {
		w.t.Fatal(err)
	}
}

const all = `SELECT COALESCE(string_agg(written||'='||kind||'/'||review, ', ' ORDER BY position),'') FROM agents.dates`

func TestChronologyFromStartToFinish(t *testing.T) {
	w := setup(t)
	w.document("The notice was served on 14 March 2024 at Jaipur. Pay by 30 April 2024 or we file suit.", "See the notification dated 1 July 2017. The loom stopped on 2 February.")
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	if len(plan.Parts) != 1 || plan.Ask || w.text("SELECT status||files||'/'||pages FROM agents.chronology_runs") != "working1/2" {
		t.Fatalf("plan %+v", plan)
	}
	run, part := w.run.String(), plan.Parts[0]
	for range 2 { // a repeat after a crash adds nothing
		_, err = do[any](w, w.a.FindDates, run, part)
		w.must(err)
	}
	if got := w.text(all); got != "14 March 2024=unsorted/open, 30 April 2024=unsorted/open, 1 July 2017=unsorted/open, 2 February=unsorted/open" {
		t.Fatalf("found %s", got)
	}
	// The model leaves one out and adds one that does not exist.
	note, err := do[string](w, w.a.SortDates, run, part)
	w.must(err)
	if got := w.text(all); note != "not_sorted" || got != "14 March 2024=event/open, 30 April 2024=deadline/open, 1 July 2017=reference/open, 2 February=unsorted/open" {
		t.Fatalf("note %q, sorted %s", note, got)
	}
	_, err = do[any](w, w.a.ClosePart, run, part, "partial", note)
	w.must(err)
	_, err = do[any](w, w.a.Finish, run, "finished")
	w.must(err)
	if got := w.text(`SELECT string_agg(f.kind||':'||d.written, ', ' ORDER BY f.kind) FROM agents.date_checks f JOIN agents.dates d ON d.id=f.date_id`); got != "possible_deadline:30 April 2024, year_missing:2 February" {
		t.Errorf("findings %s", got)
	}
	if got := w.text(`SELECT r.status||' '||p.status||' '||p.dates||' '||r.model_calls FROM agents.chronology_runs r JOIN agents.parts p ON p.run_id=r.id`); got != "finished partial 4 1" || !w.ended {
		t.Errorf("ended as %q, identity ended %v", got, w.ended)
	}
	// Building it again keeps what a lawyer decided and asks about less.
	w.sql("UPDATE agents.dates SET review='dismissed' WHERE written='30 April 2024'")
	w.newRun(false)
	w.prompts = nil
	plan, err = do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
	w.must(err)
	_, err = do[string](w, w.a.SortDates, w.run.String(), plan.Parts[0])
	w.must(err)
	if got := w.text(all); !strings.Contains(got, "30 April 2024=deadline/dismissed") || len(w.prompts) != 1 || len(w.prompts[0].Sources) != 1 {
		t.Errorf("second run: %s after %d calls", got, len(w.prompts))
	}
}

func TestTheStartOfThePromptNeverChanges(t *testing.T) {
	w := setup(t)
	w.document("On 1 May 2020 one. On 2 May 2020 two.")
	w.document("On 3 June 2021 three.")
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	for _, p := range plan.Parts {
		_, err = do[any](w, w.a.FindDates, w.run.String(), p)
		w.must(err)
		_, err = do[string](w, w.a.SortDates, w.run.String(), p)
		w.must(err)
	}
	if len(w.prompts) != 2 || w.prompts[0].Rules != w.prompts[1].Rules || w.prompts[0].Recipe != w.prompts[1].Recipe || w.prompts[0].JsonSchema != w.prompts[1].JsonSchema {
		t.Error("the fixed part of the prompt differs between documents, so it cannot be cached")
	}
}

func TestLimits(t *testing.T) {
	w := setup(t)
	if _, err := do[Plan](w, w.a.Plan, w.run.String()); err == nil || w.text("SELECT status||': '||problem FROM agents.chronology_runs") != "failed: There are no files ready to read yet." {
		t.Error("an empty matter was planned")
	}
	w.newRun(false)
	w.document(strings.Split(strings.Repeat("On 1 May 2020 it rained.|", 201), "|")[:201]...)
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	if !plan.Ask || w.text("SELECT status FROM agents.chronology_runs WHERE id=$1", w.run) != "waiting" {
		t.Error("a large job did not wait for a lawyer")
	}
	_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
	w.must(err)
	if n := w.text("SELECT count(*)::text FROM agents.dates"); n != "201" {
		t.Errorf("found %s dates on 201 pages", n)
	}
	w.sql("UPDATE agents.chronology_runs SET model_calls=3999 WHERE id=$1", w.run)
	note, err := do[string](w, w.a.SortDates, w.run.String(), plan.Parts[0])
	if err != nil || note != "limit" || len(w.prompts) != 1 {
		t.Errorf("note %q, %v after %d calls", note, err, len(w.prompts))
	}
}

func TestLosingAccessStopsTheWork(t *testing.T) {
	w := setup(t)
	w.document("On 1 May 2020 it rained.")
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	w.locked = true
	_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
	if !hasKind(err, noAccess) || w.text(all) != "" {
		t.Errorf("got %v", err)
	}
	_, err = do[any](w, w.a.Abandon, w.run.String())
	w.must(err)
	if got := w.text("SELECT r.status||' '||p.status FROM agents.chronology_runs r JOIN agents.parts p ON p.run_id=r.id"); got != "stopped stopped" {
		t.Errorf("left as %s", got)
	}
}

func TestErrorsCarryNoDocumentText(t *testing.T) {
	w := setup(t)
	w.document("On 1 May 2020 the secret loom broke.")
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
	w.must(err)
	w.reply = func(int) (string, error) { return "", errors.New("could not read: the secret loom broke") }
	if _, err = do[string](w, w.a.SortDates, w.run.String(), plan.Parts[0]); err == nil || strings.Contains(err.Error(), "loom") {
		t.Errorf("got %v", err)
	}
	w.reply = func(int) (string, error) { return "I am not sure what you mean", nil }
	if note, err := do[string](w, w.a.SortDates, w.run.String(), plan.Parts[0]); err != nil || note != "not_sorted" {
		t.Errorf("a bad reply gave %q, %v", note, err)
	}
}

func TestTimeLimits(t *testing.T) {
	w := setup(t)
	w.document("Pay within fifteen days of receipt of this notice. Appeal within 30 days from 31 January 2024.", "दिनांक १४ मार्च २०२४ से दो माह के भीतर जवाब दें। Reply within ten working days.")
	const limits = `SELECT COALESCE(string_agg(written||'='||COALESCE(start_day||'>'||ends,cannot)||'/'||review, ', ' ORDER BY position),'') FROM agents.time_limits`
	build := func() {
		t.Helper()
		plan, err := do[Plan](w, w.a.Plan, w.run.String())
		w.must(err)
		for range 2 { // a repeat after a crash adds nothing
			_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
			w.must(err)
		}
		_, err = do[any](w, w.a.Finish, w.run.String(), "finished")
		w.must(err)
	}
	build()
	if got := w.text(limits); got != "within fifteen days of receipt of this notice=/open, within 30 days from 31 January 2024=2024-01-31>2024-03-01/open, १४ मार्च २०२४ से दो माह के भीतर=2024-03-14>2024-05-14/open, within ten working days=working_days/open" {
		t.Errorf("found %s", got)
	}
	// What we worked out is never among the dates written in the file.
	if got := w.text(all); got != "31 January 2024=unsorted/open, १४ मार्च २०२४=unsorted/open" {
		t.Errorf("dates %s", got)
	}
	if got := w.text(`SELECT string_agg(f.kind||':'||l.unit, ', ' ORDER BY l.position) FROM agents.date_checks f JOIN agents.time_limits l ON l.id=f.time_limit_id`); got != "time_limit:day, time_limit:day, time_limit:month, time_limit:day" {
		t.Errorf("findings %s", got)
	}
	// Building it again keeps what a lawyer typed and decided.
	w.sql("UPDATE agents.time_limits SET start_day='2024-02-01', start_by=$1, ends='2024-02-16', review='confirmed' WHERE written LIKE 'within fifteen%'", w.asha)
	w.newRun(false)
	build()
	if got := w.text(limits); !strings.Contains(got, "receipt of this notice=2024-02-01>2024-02-16/confirmed") || strings.Count(got, ",") != 3 {
		t.Errorf("second run %s", got)
	}
}

// Reviews made before we could read Hindi belong to IDs that must not change.
func TestHindiDatesDoNotMoveOlderOnes(t *testing.T) {
	w := setup(t)
	doc := w.document("दिनांक १ मार्च २०२४ को सूचना। Served on 14 March 2024.")
	passage := uuid.NewSHA1(namespace, fmt.Appendf(nil, "%s%d", doc, 0))
	before := uuid.NewSHA1(namespace, fmt.Appendf(nil, "%s|0|14 March 2024", passage))
	w.sql(`INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence,review)
		VALUES ($1,$2,$3,$4,'letter.pdf',$5,1,0,'2024-03-14',false,'14 March 2024','Served on 14 March 2024.','confirmed')`, before, w.firm, w.matter, doc, passage)
	plan, err := do[Plan](w, w.a.Plan, w.run.String())
	w.must(err)
	_, err = do[any](w, w.a.FindDates, w.run.String(), plan.Parts[0])
	w.must(err)
	if got := w.text(all); got != "14 March 2024=unsorted/confirmed, १ मार्च २०२४=unsorted/open" {
		t.Errorf("got %s", got)
	}
}
