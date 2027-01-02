package drafts

import (
	"context"
	"crypto/ed25519"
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
	"github.com/jackc/pgx/v5/pgconn"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

const lease = "The rent of the shop at 4 Invented Lane is Rs. 25,000 each month under the lease dated 3 March 2020."
const changed = "From 1 May 2024 the sum in clause 2 is Rs. 31,000 each month."

// world stands in for the other services. The database is real.
type world struct {
	t                       *testing.T
	admin                   *pgx.Conn
	db                      *firmdb.DB
	a                       *Activities
	key                     ed25519.PrivateKey
	firm, asha, matter, run uuid.UUID
	draft, passage, doc     uuid.UUID
	mu                      sync.Mutex
	law                     string
	say                     func(prompt string) string
	locked, broken, ended   bool
	only                    []string
	amendment               string // a file that is found only by looking inside it
}
type work struct {
	corepb.WorkServiceClient
	*world
}
type search struct {
	spb.SearchServiceClient
	*world
}
type library struct {
	cpb.CorpusServiceClient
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
func (w work) OpenWork(context.Context, *corepb.OpenWorkRequest, ...grpc.CallOption) (*corepb.OpenWorkResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.locked {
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
func (w search) SearchMatter(_ context.Context, in *spb.SearchMatterRequest, _ ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.only = in.FileIds
	if w.broken {
		return nil, errors.New("a message that repeats " + lease)
	}
	if w.amendment != "" {
		found := &spb.SearchMatterResponse{}
		if slices.Contains(in.FileIds, w.amendment) {
			found.Passages = append(found.Passages, &spb.Passage{Id: uuid.NewString(), FileId: w.amendment, FileName: "amendment.pdf", Page: 1, Text: changed})
		} else {
			for range 12 {
				found.Passages = append(found.Passages, &spb.Passage{Id: uuid.NewString(), FileId: w.doc.String(), FileName: "lease.pdf", Page: 2, Text: lease})
			}
		}
		return found, nil
	}
	return &spb.SearchMatterResponse{Passages: []*spb.Passage{{Id: w.passage.String(), FileId: w.doc.String(), FileName: "lease.pdf", Page: 2, Text: lease}}}, nil
}
func (w library) SearchLaw(context.Context, *cpb.SearchLawRequest, ...grpc.CallOption) (*cpb.SearchLawResponse, error) {
	if w.law == "" {
		return &cpb.SearchLawResponse{}, nil
	}
	return &cpb.SearchLawResponse{Passages: []*cpb.Passage{{Id: uuid.NewString(), Title: "Invented v. Imagined", Text: w.law, Citations: []string{"(2001) 1 SCC 1"}, Decided: "2001-01-01", Paragraph: 7}}}, nil
}
func (m model) Generate(_ context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	prompt := in.Turns[0].Text
	switch in.Job {
	case "scope_check":
		if strings.Contains(prompt, "poem") {
			return &stream{text: `{"decision":"refused"}`}, nil
		}
		return &stream{text: `{"decision":"legal"}`}, nil
	case "claim_support":
		if strings.Contains(prompt, "invented fact") {
			return &stream{text: `{"verdict":"not_supported","answers_question":true}`}, nil
		}
		return &stream{text: `{"verdict":"supported","answers_question":true}`}, nil
	}
	return &stream{text: m.say(prompt)}, nil
}

func setup(t *testing.T) *world {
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
	recipe, err := recipes.LoadDraft()
	if err != nil {
		t.Fatal(err)
	}
	public, key, _ := ed25519.GenerateKey(nil)
	w := &world{t: t, admin: admin, db: db, key: key, firm: uuid.New(), asha: uuid.New(), matter: uuid.New(), run: uuid.New(), draft: uuid.New(), passage: uuid.New(), doc: uuid.New()}
	w.a = &Activities{Base: job.Base{DB: db, Work: work{world: w}, Public: public}, Files: search{world: w}, Law: library{world: w}, Models: model{world: w}, Recipe: recipe}
	client := uuid.New()
	w.sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'asha@example.test')", w.asha, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", w.matter, w.firm, client)
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", w.firm, w.matter, w.asha)
	w.sql("INSERT INTO agents.drafts (id,firm_id,matter_id,title,item_id,version_id,template,recipe_version,started_by) VALUES ($1,$2,$3,'Rent notice',$4,$5,'Notice',1,$6)", w.draft, w.firm, w.matter, uuid.New(), uuid.New(), w.asha)
	w.next()
	return w
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) next() {
	w.run = uuid.New()
	w.sql("INSERT INTO agents.draft_runs (id,firm_id,matter_id,draft_id,started_by) VALUES ($1,$2,$3,$4,$5)", w.run, w.firm, w.matter, w.draft, w.asha)
}

func (w *world) section(heading, template, ask string) uuid.UUID {
	id := uuid.New()
	w.sql("INSERT INTO agents.draft_sections (id,firm_id,matter_id,draft_id,position,heading,template,ask,status,run_id) SELECT $1,$2,$3,$4,count(*),$5,$6,$7,'queued',$8 FROM agents.draft_sections", id, w.firm, w.matter, w.draft, heading, template, ask, w.run)
	return id
}

func (w *world) write(env func(*testsuite.TestWorkflowEnvironment)) (string, error) {
	var suite testsuite.WorkflowTestSuite
	e := suite.NewTestWorkflowEnvironment()
	e.SetTestTimeout(time.Minute)
	e.RegisterActivityWithOptions(w.a, activity.RegisterOptions{Name: Prefix})
	var seen strings.Builder
	var mu sync.Mutex
	e.SetOnActivityStartedListener(func(info *activity.Info, _ context.Context, args converter.EncodedValues) {
		mu.Lock()
		defer mu.Unlock()
		var a, b string
		_ = args.Get(&a, &b)
		fmt.Fprintln(&seen, info.ActivityType.Name, a, b)
	})
	if env != nil {
		env(e)
	}
	e.ExecuteWorkflow(WriteDraft, w.run.String(), 2)
	if !e.IsWorkflowCompleted() {
		w.t.Fatal("it did not end")
	}
	err := e.GetWorkflowError()
	if err != nil {
		seen.WriteString(err.Error())
	}
	return seen.String(), err
}

func (w *world) text(q string, a ...any) (s string) {
	w.t.Helper()
	if err := w.admin.QueryRow(context.Background(), q, a...).Scan(&s); err != nil {
		w.t.Fatal(err)
	}
	return s
}

// paragraphs lists what stands in the draft now.
func (w *world) paragraphs() string {
	return w.text(`SELECT coalesce(string_agg(s.heading||' '||b.kind||': '||b.text||' ('||jsonb_array_length(b.sources)||')', chr(10) ORDER BY s.position, b.position),'') FROM agents.draft_sections s JOIN agents.draft_paragraphs b ON b.section_id=s.id AND b.version=s.version WHERE NOT b.removed`)
}

func (w *world) sections() string {
	return w.text(`SELECT string_agg(heading||' '||status||' v'||version||' left out '||left_out||' '||note, chr(10) ORDER BY position) FROM agents.draft_sections`)
}

// ready tries to mark the draft ready as the lawyer, the way the API does.
func (w *world) ready() error {
	who := w.who()
	return w.db.Write(context.Background(), who, func(tx pgx.Tx) error {
		_, err := tx.Exec(context.Background(), `UPDATE agents.drafts SET ready_by=$2, ready_at=now() WHERE id=$1`, w.draft, w.asha)
		return err
	})
}

func (w *world) who() authz.AccessScope {
	token, _ := authz.Issue(w.key, w.firm, w.asha, time.Now())
	who, err := authz.Verify(w.key.Public().(ed25519.PublicKey), token)
	if err != nil {
		w.t.Fatal(err)
	}
	return who
}

func same(t *testing.T, got, want string) {
	t.Helper()
	if strings.TrimSpace(got) != strings.TrimSpace(want) {
		t.Errorf("got\n%s\nwant\n%s", got, strings.TrimSpace(want))
	}
}

func TestGapsAreFilledOnlyFromTheFiles(t *testing.T) {
	w := setup(t)
	w.sql("INSERT INTO agents.draft_files VALUES ($1,$2,$3,$4,'lease.pdf')", w.draft, w.firm, w.matter, w.doc)
	w.section("Opening", "We write for our client.", "")
	w.section("Lease", "The rent is [[monthly rent]].\nThe lease is dated [[date]] and the deposit is [[deposit]].\nYou owe [[sum owed]].\nThe tenant is [[tenant]].\nThe shop is at [[place]].", "")
	w.say = func(prompt string) string {
		if !strings.Contains(prompt, "1. monthly rent\n2. date\n3. deposit\n4. sum owed\n5. tenant\n6. place") {
			t.Errorf("the gaps: %s", prompt)
		}
		return `{"gaps":[{"gap":1,"value":"Rs. 25,000","source":"S1","quote":"Rs. 25,000 each month"},{"gap":2,"value":"3 March 2020 [S1]","source":"[s1]","quote":"the lease dated 3 March 2020"},
			{"gap":3,"value":"Rs. 99","source":"S1","quote":"is Rs. 25,000 each month"},{"gap":4,"value":"Rs. 25,000","source":"S1","quote":"words that are not there"},
			{"gap":5,"value":"an invented fact","source":"S1","quote":"The rent of the shop"},{"gap":6,"value":"4 Invented Lane","source":"S9","quote":"4 Invented Lane"},{"gap":42,"value":"x","source":"S1","quote":"x"}]}`
	}
	seen, err := w.write(nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, w.paragraphs(), `
Opening template: We write for our client. (0)
Lease sourced: The rent is Rs. 25,000. (1)
Lease check: The lease is dated 3 March 2020 and the deposit is [[deposit]]. (1)
Lease check: You owe [[sum owed]]. (0)
Lease check: The tenant is [[tenant]]. (0)
Lease check: The shop is at [[place]]. (0)`)
	same(t, w.sections(), "Opening written v1 left out 0 \nLease written v1 left out 5 ")
	if len(w.only) != 1 || w.only[0] != w.doc.String() || !w.ended {
		t.Errorf("searched %v, identity given back: %v", w.only, w.ended)
	}
	for _, words := range []string{"25,000", "Lease", "rent", "2020"} {
		if strings.Contains(seen, words) {
			t.Errorf("Temporal was told %q:\n%s", words, seen)
		}
	}
	if got := w.text(`SELECT sources->0->>'quote'||' p'||(sources->0->>'page')||' '||(sources->0->>'title') FROM agents.draft_paragraphs WHERE kind='sourced'`); got != "Rs. 25,000 each month p2 lease.pdf" {
		t.Errorf("the source: %s", got)
	}
}

func TestOwnSectionsKeepUnsourcedWordsMarked(t *testing.T) {
	w := setup(t)
	w.law = "A notice must give the tenant a fair time to pay."
	w.section("Demand", "", "Ask for the rent")
	w.say = func(string) string {
		return `{"paragraphs":[{"text":"The lease sets the rent at Rs. 25,000.","sources":["S1"],"quote":"is Rs. 25,000 each month"},
			{"text":"We therefore ask you to pay [[now]].","sources":[],"quote":""},
			{"text":"This is an invented fact.","sources":["S1"],"quote":"is Rs. 25,000 each month"},
			{"text":"This follows from Ram v. Shyam, (2010) 5 SCC 1.","sources":[],"quote":""},
			{"text":"The tenant said \"I will never pay you\".","sources":[],"quote":""},
			{"text":"A tenant needs a fair time.","sources":["S2"],"quote":"a fair time to pay"}]}`
	}
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	same(t, w.paragraphs(), `
Demand sourced: The lease sets the rent at Rs. 25,000. (1)
Demand check: We therefore ask you to pay [now]. (0)
Demand check: This is an invented fact. (0)
Demand sourced: A tenant needs a fair time. (1)`)
	same(t, w.sections(), "Demand written v1 left out 2 ")
	var pg *pgconn.PgError
	if err := w.ready(); !errors.As(err, &pg) || pg.Code != "23514" {
		t.Errorf("a draft with open marks became ready: %v", err)
	}
	w.sql("UPDATE agents.draft_paragraphs SET confirmed_by=$1, confirmed_at=now() WHERE kind='check'", w.asha)
	if err := w.ready(); err != nil {
		t.Errorf("a settled draft: %v", err)
	}
	// A source can be found later. The words stay as they are, and "ready" ends.
	id := w.text("SELECT id::text FROM agents.draft_paragraphs WHERE text LIKE 'We therefore%'")
	w.next()
	w.sql("UPDATE agents.draft_runs SET paragraph_id=$2 WHERE id=$1", w.run, id)
	w.say = func(string) string { return `{"source":"S2","quote":"a fair time to pay"}` }
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	if got := w.text("SELECT kind||' '||(sources->0->>'quote')||' '||(SELECT ready_at IS NULL FROM agents.drafts) FROM agents.draft_paragraphs WHERE id=$1", id); got != "sourced a fair time to pay true" {
		t.Errorf("the paragraph is %s", got)
	}
	// A new version replaces the section and keeps the old one.
	w.next()
	w.sql("UPDATE agents.draft_sections SET status='queued', run_id=$1", w.run)
	w.say = func(string) string { return "not JSON" }
	if _, err := w.write(nil); err != nil || !strings.HasPrefix(w.sections(), "Demand written v1 left out 0 Nothing was found") {
		t.Errorf("nothing written must keep what was there: %s, %v", w.sections(), err)
	}
}

func TestOneBadSectionDoesNotStopTheRest(t *testing.T) {
	w := setup(t)
	w.section("Fixed", "Words of the firm.", "")
	w.section("Poem", "", "Write a poem")
	w.section("Broken", "The rent is [[rent]].", "")
	w.broken = true
	seen, err := w.write(nil)
	if err != nil {
		t.Fatal(err)
	}
	same(t, w.sections(), `
Fixed written v1 left out 0 
Poem failed v0 left out 0 legalAI does not help with this kind of request.
Broken failed v0 left out 0 This section could not be written. Try again.`)
	if strings.Contains(seen, "Invented Lane") || w.text("SELECT status FROM agents.draft_runs") != "done" {
		t.Errorf("Temporal saw:\n%s", seen)
	}
}

func TestStopAndLostAccess(t *testing.T) {
	for name, lose := range map[string]bool{"stopped by the lawyer": false, "access taken away": true} {
		w := setup(t)
		for i := range 5 {
			w.section(fmt.Sprint("Part ", i), "The rent is [[rent]].", "")
		}
		var env *testsuite.TestWorkflowEnvironment
		w.say = func(string) string {
			if lose {
				w.locked = true // the lock is held by the caller
			} else {
				env.SignalWorkflow(Signal, "stop")
			}
			return `{"gaps":[]}`
		}
		if _, err := w.write(func(e *testsuite.TestWorkflowEnvironment) { env = e }); err != nil {
			t.Fatal(err)
		}
		if got := w.text("SELECT (SELECT status FROM agents.draft_runs)||' '||count(*) FILTER (WHERE status IN ('queued','writing'))||' '||(count(*) FILTER (WHERE status='stopped')>0) FROM agents.draft_sections"); got != "stopped 0 true" {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// Ready and a change at the same moment: whichever comes second must see the first.
func TestReadyAndAChangeAtTheSameMoment(t *testing.T) {
	w := setup(t)
	id := w.section("Fixed", "Words of the firm.", "")
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for i := range 25 {
		w.sql("DELETE FROM agents.draft_paragraphs WHERE kind='check'")
		w.sql("UPDATE agents.drafts SET ready_by=NULL, ready_at=NULL")
		var both sync.WaitGroup
		both.Add(2)
		go func() { defer both.Done(); _ = w.ready() }()
		go func() {
			defer both.Done()
			if err := w.db.Write(ctx, w.who(), func(tx pgx.Tx) error {
				_, err := tx.Exec(ctx, "INSERT INTO agents.draft_paragraphs (id,firm_id,matter_id,section_id,version,position,kind,text) VALUES ($1,$2,$3,$4,1,9,'check','Is this right?')", uuid.New(), w.firm, w.matter, id)
				return err
			}); err != nil {
				t.Error(err)
			}
		}()
		both.Wait()
		if w.text("SELECT (ready_at IS NULL)::text FROM agents.drafts") != "true" {
			t.Fatalf("round %d: ready with something open", i)
		}
	}
}

func TestAFilledGapThatNeedsALookSaysWhich(t *testing.T) {
	w := setup(t)
	w.section("Lease", "The rent is [[monthly rent]] and the notice is [[months of notice]].\nRepaid: [[loan repaid]].", "")
	w.say = func(string) string {
		return `{"gaps":[{"gap":1,"value":"Rs. 25,000","source":"S1","quote":"Rs. 25,000 each month"},{"gap":3,"value":"Rs. 25,000","source":"S1","quote":"Rs. 25,000 each month"}]}`
	}
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	if got := w.text("SELECT string_agg(kind||': '||note, '|' ORDER BY position) FROM agents.draft_paragraphs"); got != "check: Something is missing here.|check: “Rs. 25,000”: "+doubt.Far {
		t.Errorf("the notes: %s", got)
	}
}

// The amendment of a lease is read with it, also when its words are not the ones
// looked for, unless the lawyer chose the files.
func TestADraftReadsWhatChangesAPaperItFound(t *testing.T) {
	w := setup(t)
	w.amendment = uuid.NewString()
	w.sql(`INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,decided_by) VALUES ($1,gen_random_uuid(),$2,$3,$4,'changes','confirmed','lawyer',$5)`, w.firm, w.matter, w.amendment, w.doc, w.asha)
	var told string
	w.say = func(prompt string) string {
		told = prompt
		return `{"gaps":[]}`
	}
	w.section("Lease", "The rent is [[monthly rent]].", "")
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(told, " changes S1,") || len(w.only) != 1 || w.only[0] != w.amendment {
		t.Errorf("searched last in %v, told %s", w.only, told)
	}
	w.sql("INSERT INTO agents.draft_files VALUES ($1,$2,$3,$4,'lease.pdf')", w.draft, w.firm, w.matter, w.doc)
	w.next()
	w.section("Rent", "The rent is [[monthly rent]].", "")
	if _, err := w.write(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(told, "belong together") || w.only[0] != w.doc.String() {
		t.Errorf("with chosen files: searched last in %v, told %s", w.only, told)
	}
}
