package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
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
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/research/internal/answer"
	"legalai.local/legalai/services/research/internal/threads"
	"legalai.local/legalai/services/research/migrations"
	"sync"
)

// engine writes one paragraph each time the test allows it. Questions run side by side.
type engine struct {
	mu    sync.Mutex
	asked []answer.Question
	next  chan string
	gone  chan error
}

// last is the first question that fits, looking from the newest, or an empty one.
func (e *engine) last(fits func(answer.Question) bool) answer.Question {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i := len(e.asked) - 1; i >= 0; i-- {
		if fits == nil || fits(e.asked[i]) {
			return e.asked[i]
		}
	}
	return answer.Question{}
}

func (e *engine) Run(ctx context.Context, q answer.Question, out answer.Out) (answer.Result, error) {
	e.mu.Lock()
	e.asked = append(e.asked, q)
	e.mu.Unlock()
	for {
		select {
		case <-ctx.Done():
			e.gone <- ctx.Err()
			return answer.Result{}, ctx.Err()
		case text, more := <-e.next:
			if !more {
				return answer.Result{Outcome: answer.Answered, Removed: 1, Reasons: map[verifier.Reason]int{verifier.NoFigure: 1},
					Read: []answer.Source{{Kind: answer.Law, ID: "p", Title: "A v. B"}}, AskNext: []string{"Was it overruled?"}}, nil
			}
			if block, sum := strings.CutPrefix(text, "sum:"); sum {
				if err := out.Paragraph(answer.Block{Section: writer.Conclusion, Text: block, Quoted: true, Warning: doubt.Unread, Sources: []answer.Source{{Kind: answer.File, ID: "f"}},
					Calculation: &writer.Calculation{Label: "Total", Result: "₹3", Working: "₹1 + ₹2 = ₹3", Notes: []string{}, Figures: []writer.Figure{{What: "First", Written: "Rs. 1", Source: 1, Warning: doubt.Unread}}}}); err != nil {
					return answer.Result{}, err
				}
				continue
			}
			if err := out.Paragraph(answer.Block{Text: text, Quoted: true, Sources: []answer.Source{{Kind: answer.Law, ID: "p", Title: "A v. B", Citations: []string{"INSC:1989:1"}, Paragraph: 7, Page: 3}}}); err != nil {
				e.gone <- err
				return answer.Result{}, err
			}
		}
	}
}

type world struct {
	figures                 *gatewayFigures
	t                       *testing.T
	url                     string
	key                     ed25519.PrivateKey
	admin                   *pgx.Conn
	svc                     *threads.Service
	used                    *activity
	firm, asha, bilal, proj uuid.UUID
	e                       *engine
	law                     *library
}

func setup(t *testing.T) *world {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_research", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "research", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	w := &world{t: t, firm: uuid.New(), asha: uuid.New(), bilal: uuid.New(), proj: uuid.New(), e: &engine{next: make(chan string), gone: make(chan error, 4)}, law: &library{}}
	if w.admin, err = pgx.Connect(ctx, adminURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.admin.Close(ctx) })
	client := uuid.New()
	w.sql("INSERT INTO core.firms VALUES ($1,'F')", w.firm)
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@example.test'),($2,$3,'b@example.test')", w.asha, w.bilal, w.firm)
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", w.proj, w.firm, client)
	w.member(w.asha, "owner")
	w.svc = threads.New(db, w.e)
	w.used = &activity{}
	w.svc.Activity, w.svc.Skills = w.used, shelf{}
	w.svc.Beat = 20 * time.Millisecond
	pub, key, _ := ed25519.GenerateKey(nil)
	w.key = key
	w.figures = &gatewayFigures{}
	srv := httptest.NewServer(New(w.svc, w.law, nil, w.figures, rewriter{}, pub))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { c, cancel := context.WithCancel(ctx); cancel(); w.svc.Close(c) })
	w.url = srv.URL
	return w
}

// activity stands in for core's: no limit, and it keeps what it was told.
type activity struct {
	mu       sync.Mutex
	logs     []string
	together bool   // the firm lets a thread read two matters
	during   func() // what happens while core is asked
}

func (a *activity) CheckUsage(context.Context, *corepb.CheckUsageRequest, ...grpc.CallOption) (*corepb.CheckUsageResponse, error) {
	return &corepb.CheckUsageResponse{}, nil
}

// CheckFiles knows one file.
func (a *activity) CheckFiles(_ context.Context, in *corepb.CheckFilesRequest, _ ...grpc.CallOption) (*corepb.CheckFilesResponse, error) {
	if len(in.FileIds) != 1 || in.FileIds[0] != knownFile {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &corepb.CheckFilesResponse{}, nil
}

const knownFile = "0b1c2d3e-0000-4000-8000-000000000001"

// rewriter words every question the same way.
type rewriter struct{ mpb.ModelGatewayServiceClient }

type reworded struct {
	grpc.ClientStream
	sent bool
}

func (r *reworded) Recv() (*mpb.GenerateResponse, error) {
	if r.sent {
		return nil, io.EOF
	}
	r.sent = true
	return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: `{"clearer":"Is the lease still in force?"}`}}, nil
}

func (rewriter) Generate(_ context.Context, in *mpb.GenerateRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[mpb.GenerateResponse], error) {
	if in.Job != "query_rewrite" {
		return nil, status.Error(codes.Internal, "unexpected job")
	}
	return &reworded{}, nil
}

func (a *activity) LogUse(_ context.Context, in *corepb.LogUseRequest, _ ...grpc.CallOption) (*corepb.LogUseResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = append(a.logs, in.Action)
	return &corepb.LogUseResponse{}, nil
}

func (a *activity) ListUnsureReadings(context.Context, *corepb.ListUnsureReadingsRequest, ...grpc.CallOption) (*corepb.ListUnsureReadingsResponse, error) {
	return &corepb.ListUnsureReadingsResponse{}, nil
}

func (w *world) sql(q string, a ...any) {
	w.t.Helper()
	if _, err := w.admin.Exec(context.Background(), q, a...); err != nil {
		w.t.Fatal(err)
	}
}
func (w *world) member(u uuid.UUID, role string) {
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,$4) ON CONFLICT (firm_id,matter_id,person_id) DO UPDATE SET role=EXCLUDED.role", w.firm, w.proj, u, role)
}
func (w *world) open(u uuid.UUID, method, path, body, lastID string) *http.Response {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	w.t.Cleanup(cancel)
	r, _ := http.NewRequestWithContext(ctx, method, w.url+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	token, _ := authz.Issue(w.key, w.firm, u, time.Now())
	r.Header.Set(authz.Header, token)
	if lastID != "" {
		r.Header.Set("Last-Event-ID", lastID)
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		w.t.Fatal(err)
	}
	return res
}
func (w *world) call(want int, u uuid.UUID, method, path, body string) string {
	w.t.Helper()
	res := w.open(u, method, path, body, "")
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		w.t.Fatalf("%s %s: got %d %s, want %d", method, path, res.StatusCode, b, want)
	}
	return string(b)
}
func (w *world) ask(extra string) (question, thread string) {
	w.t.Helper()
	question = uuid.NewString()
	var s Started
	_ = json.Unmarshal([]byte(w.call(202, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+question+`","text":"What is the law?"`+extra+`}`)), &s)
	return question, s.ThreadId.String()
}
func (w *world) until(res *http.Response, want string) string {
	w.t.Helper()
	var got strings.Builder
	buf := make([]byte, 4096)
	for !strings.Contains(got.String(), want) {
		n, err := res.Body.Read(buf)
		got.Write(buf[:n])
		// The last piece can arrive together with the end of the stream.
		if err != nil && !strings.Contains(got.String(), want) {
			w.t.Fatalf("stream ended before %q: %s", want, got.String())
		}
	}
	return got.String()
}
func (w *world) stops(why string) {
	w.t.Helper()
	select {
	case <-w.e.gone:
	case <-time.After(5 * time.Second):
		w.t.Fatalf("the answer kept running after %s", why)
	}
}

func TestStreamDropAndResume(t *testing.T) {
	w := setup(t)
	q, thread := w.ask("")
	events := "/v1/questions/" + q + "/events"
	first := w.open(w.asha, "GET", events, "", "")
	w.e.next <- "First point."
	if got := w.until(first, "First point."); !strings.Contains(got, "id: 1\n") || !strings.Contains(got, `"paragraph":7`) {
		t.Errorf("event is missing its number or source: %s", got)
	}
	first.Body.Close() // the Wi-Fi drops
	w.e.next <- "Second point."
	close(w.e.next)
	again := w.open(w.asha, "GET", events, "", "1")
	defer again.Body.Close()
	if got := w.until(again, "event: end"); strings.Contains(got, "First point.") || !strings.Contains(got, "Second point.") {
		t.Errorf("resuming repeated or lost a paragraph: %s", got)
	}
	full := w.call(200, w.asha, "GET", "/v1/threads/"+thread, "")
	if !strings.Contains(full, "First point.") || !strings.Contains(full, "Second point.") || !strings.Contains(full, `"status":"answered"`) || !strings.Contains(full, `"removed":1`) {
		t.Errorf("the saved thread is incomplete: %s", full)
	}
}

func TestASumIsStreamedAndSavedAlike(t *testing.T) {
	w := setup(t)
	q, thread := w.ask("")
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	defer res.Body.Close()
	w.e.next <- "sum:Total: ₹3"
	w.e.next <- "A point of law."
	close(w.e.next)
	streamed := w.until(res, "event: end")
	saved := w.call(200, w.asha, "GET", "/v1/threads/"+thread, "")
	for _, want := range []string{`"section":"conclusion"`, `"working":"₹1 + ₹2 = ₹3"`, `"written":"Rs. 1"`, doubt.Unread} {
		if !strings.Contains(streamed, want) || !strings.Contains(saved, want) {
			t.Errorf("%s is missing:\n%s\n%s", want, streamed, saved)
		}
	}
	var full Thread
	if err := json.Unmarshal([]byte(saved), &full); err != nil {
		t.Fatal(err)
	}
	got := full.Questions[0]
	if len(got.SourcesRead) != 1 || len(got.AskNext) != 1 || len(got.RemovedWhy) != 1 || got.RemovedWhy[0].Points != 1 || got.LookIn != "both" {
		t.Errorf("how it came about is incomplete: %+v", got)
	}
	// One of two paragraphs needs a look, so half of the answer is in doubt.
	if got.Confidence == nil || got.Confidence.Level != ConfidenceLevelLow {
		t.Errorf("confidence %+v", got.Confidence)
	}
}

func TestConfidenceComesFromTheChecks(t *testing.T) {
	yes, no, look, kind := true, false, "Look", Overruled
	sound := Paragraph{Quoted: &yes}
	for name, c := range map[string]struct {
		q    Question
		want ConfidenceLevel
		why  int
	}{
		"every check passed":        {Question{Paragraphs: []Paragraph{sound, sound}}, ConfidenceLevelHigh, 0},
		"no exact quote":            {Question{Paragraphs: []Paragraph{sound, {Quoted: &no}}}, ConfidenceLevelMedium, 1},
		"one of three needs a look": {Question{Paragraphs: []Paragraph{sound, sound, {Quoted: &yes, Warning: &look}}}, ConfidenceLevelMedium, 1},
		"half needs a look":         {Question{Paragraphs: []Paragraph{sound, {Quoted: &yes, Warning: &look}}}, ConfidenceLevelLow, 1},
		"a point was removed":       {Question{Paragraphs: []Paragraph{sound}, Removed: 1}, ConfidenceLevelMedium, 1},
		"more removed than shown":   {Question{Paragraphs: []Paragraph{sound}, Removed: 2}, ConfidenceLevelLow, 1},
		"only exact words":          {Question{Paragraphs: []Paragraph{sound}, KeywordOnly: true}, ConfidenceLevelMedium, 1},
		"a case was overruled":      {Question{Paragraphs: []Paragraph{{Quoted: &yes, Sources: []Source{{Later: &LaterSummary{Checked: true, Kind: &kind}}}}}}, ConfidenceLevelMedium, 1},
		"later cases not checked":   {Question{Paragraphs: []Paragraph{{Quoted: &yes, Sources: []Source{{Later: &LaterSummary{}}}}}}, ConfidenceLevelMedium, 1},
	} {
		if got := confidence(c.q); got == nil || got.Level != c.want || len(got.Reasons) != c.why {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if confidence(Question{}) != nil || confidence(Question{Paragraphs: []Paragraph{sound, {}}}) != nil {
		t.Error("nothing is said about no answer, or about one saved before the checks were kept")
	}
}

func TestPrivacy(t *testing.T) {
	w := setup(t)
	q, thread := w.ask("")
	base := "/v1/matters/" + w.proj.String()
	hidden := w.call(404, w.bilal, "GET", "/v1/threads/"+thread, "")
	if hidden != w.call(404, w.bilal, "GET", "/v1/threads/"+uuid.NewString(), "") {
		t.Error("a hidden thread can be told apart from a missing one")
	}
	w.call(404, w.bilal, "GET", "/v1/questions/"+q+"/events", "")
	w.call(404, w.bilal, "POST", "/v1/questions/"+q+"/stop", "")
	w.call(404, w.bilal, "GET", base+"/threads", "")
	body := `{"id":"` + uuid.NewString() + `","text":"hello"}`
	w.call(404, w.bilal, "POST", base+"/questions", body)
	w.member(w.bilal, "viewer")
	w.call(200, w.bilal, "GET", "/v1/threads/"+thread, "")
	w.call(404, w.bilal, "POST", base+"/questions", body)                            // viewers read, they do not ask
	w.call(404, w.bilal, "POST", base+"/questions", `{"id":"`+q+`","text":"hello"}`) // someone else's question id
	w.call(400, w.asha, "POST", base+"/questions", `{"id":"`+uuid.NewString()+`","text":"x","lookIn":"everywhere"}`)
	w.call(400, w.asha, "POST", base+"/questions", `{"id":"`+uuid.NewString()+`","text":"   "}`)                           // empty
	w.call(400, w.asha, "POST", base+"/questions", `{"id":"`+uuid.NewString()+`","text":"`+strings.Repeat("x", 2001)+`"}`) // too long
	close(w.e.next)
}

func TestAThreadStaysInItsMatter(t *testing.T) {
	w := setup(t)
	_, thread := w.ask("")
	other, client := uuid.New(), uuid.New()
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'D',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Q','litigation')", other, w.firm, client)
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", w.firm, other, w.asha)
	w.call(404, w.asha, "POST", "/v1/matters/"+other.String()+"/questions", `{"id":"`+uuid.NewString()+`","threadId":"`+thread+`","text":"mix"}`)
	w.sql("UPDATE core.matters SET status='closed' WHERE id=$1", other)
	w.call(404, w.asha, "POST", "/v1/matters/"+other.String()+"/questions", `{"id":"`+uuid.NewString()+`","text":"closed"}`)
	close(w.e.next)
}

func TestADoubleClickAsksOnce(t *testing.T) {
	w := setup(t)
	q, thread := w.ask("")
	var s Started
	_ = json.Unmarshal([]byte(w.call(202, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+q+`","text":"What is the law?"}`)), &s)
	if s.ThreadId.String() != thread {
		t.Error("the second click started another thread")
	}
	w.used.mu.Lock()
	if strings.Join(w.used.logs, ",") != "question.asked" {
		t.Errorf("core was told %v, want the question asked once", w.used.logs)
	}
	w.used.mu.Unlock()
	w.e.next <- "Once."
	select {
	case w.e.next <- "Twice.":
		// The single writer may take this too. A second writer would save number 1 again and fail.
	case <-time.After(time.Second):
	}
	close(w.e.next)
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	defer res.Body.Close()
	if got := w.until(res, "event: end"); strings.Count(got, "Once.") != 1 || !strings.Contains(got, `"answered"`) {
		t.Error(got)
	}
}

func TestStopButton(t *testing.T) {
	w := setup(t)
	q, _ := w.ask("")
	w.call(204, w.asha, "POST", "/v1/questions/"+q+"/stop", "")
	w.stops("the person pressed stop")
	if got := w.call(200, w.asha, "GET", "/v1/questions/"+q+"/events", ""); !strings.Contains(got, `"stopped"`) {
		t.Error(got)
	}
}

func TestAnAnswerNobodyWatchesStops(t *testing.T) {
	w := setup(t)
	w.svc.Grace = 100 * time.Millisecond
	w.ask("")
	w.stops("everyone left")
}

func TestLosingAccessStopsTheAnswer(t *testing.T) {
	w := setup(t)
	q, _ := w.ask("")
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	defer res.Body.Close()
	w.e.next <- "Before the wall."
	w.until(res, "Before the wall.")
	w.sql("INSERT INTO core.ethical_walls (firm_id,person_id,matter_id,reason,created_by) VALUES ($1,$2,$3,'x',$2)", w.firm, w.asha, w.proj)
	w.stops("a wall was added")
	rest, _ := io.ReadAll(res.Body)
	if strings.Contains(string(rest), "paragraph") || strings.Contains(string(rest), "event: end") {
		t.Errorf("something was sent after the wall: %s", rest)
	}
	w.call(404, w.asha, "GET", "/v1/questions/"+q+"/events", "")
}

func TestADeadWriterIsReported(t *testing.T) {
	w := setup(t)
	q, _ := w.ask("")
	close(w.e.next)
	w.sql("SELECT pg_sleep(0.1)")
	w.sql("UPDATE research.questions SET status='running', beat_at=now()-interval '1 hour' WHERE id=$1", q)
	if got := w.call(200, w.asha, "GET", "/v1/questions/"+q+"/events", ""); !strings.Contains(got, `"failed"`) {
		t.Error(got)
	}
}

func TestTheLawyerChoosesFilesThreadsAndLength(t *testing.T) {
	w := setup(t)
	first, earlier := w.ask("")
	res := w.open(w.asha, "GET", "/v1/questions/"+first+"/events", "", "")
	w.e.next <- "The lease ended."
	close(w.e.next)
	w.until(res, "event: end")
	res.Body.Close()
	w.e.next = make(chan string)
	close(w.e.next)

	q, thread := w.ask(`,"fileIds":["` + knownFile + `","` + knownFile + `"],"readThreads":["` + earlier + `"],"length":"short"`)
	res = w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	w.until(res, "event: end")
	res.Body.Close()
	got := w.e.last(nil)
	if len(got.Files) != 1 || got.Files[0] != knownFile || got.Length != "short" || len(got.Named) != 1 {
		t.Fatalf("the engine was asked %+v", got)
	}
	if n := got.Named[0]; n.Question != "What is the law?" || n.Answer != "The lease ended." || len(n.Cited) != 1 || n.Cited[0].ID != "p" {
		t.Errorf("the named thread gave %+v", n)
	}
	var full Thread
	if err := json.Unmarshal([]byte(w.call(200, w.asha, "GET", "/v1/threads/"+thread, "")), &full); err != nil {
		t.Fatal(err)
	}
	if s := full.Questions[0]; len(s.FileIds) != 1 || s.Length != LengthShort || len(s.ReadThreads) != 1 || s.ReadThreads[0].Answers != 1 || s.ReadThreads[0].Title != "What is the law?" {
		t.Errorf("saved as %+v", s)
	}

	other, client := uuid.New(), uuid.New()
	w.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'D',$3)", client, w.firm, w.asha)
	w.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'Q','litigation')", other, w.firm, client)
	w.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", w.firm, other, w.asha)
	refused := func(want int, matter uuid.UUID, extra string) {
		t.Helper()
		w.call(want, w.asha, "POST", "/v1/matters/"+matter.String()+"/questions", `{"id":"`+uuid.NewString()+`","text":"mix"`+extra+`}`)
	}
	refused(404, other, `,"readThreads":["`+earlier+`"]`) // she is on both matters
	refused(404, w.proj, `,"readThreads":["`+uuid.NewString()+`"]`)
	refused(404, w.proj, `,"fileIds":["`+uuid.NewString()+`"]`)
	refused(400, w.proj, `,"fileIds":["`+knownFile+`"],"lookIn":"law"`)
	refused(400, w.proj, `,"length":"endless"`)
	refused(400, w.proj, `,"readThreads":["`+strings.Join([]string{earlier, earlier, earlier, earlier}, `","`)+`"]`)
}

func TestAClearerQuestionIsOnlyProposed(t *testing.T) {
	w := setup(t)
	defer close(w.e.next)
	path := "/v1/matters/" + w.proj.String() + "/clearer-question"
	if got := w.call(200, w.asha, "POST", path, `{"text":"lease still in force or not"}`); !strings.Contains(got, `"outcome":"clearer"`) || !strings.Contains(got, "Is the lease still in force?") {
		t.Error(got)
	}
	if got := w.call(200, w.asha, "POST", path, `{"text":"Draw me a picture of a cat"}`); !strings.Contains(got, `"outcome":"refused"`) {
		t.Error(got)
	}
	w.call(400, w.asha, "POST", path, `{"text":"  "}`)
	w.call(404, w.bilal, "POST", path, `{"text":"lease still in force or not"}`)
	w.member(w.bilal, "viewer")
	w.call(404, w.bilal, "POST", path, `{"text":"lease still in force or not"}`)
	if got := w.call(200, w.asha, "GET", "/v1/matters/"+w.proj.String()+"/threads", ""); strings.Contains(got, "lease") {
		t.Errorf("a proposal started a thread: %s", got)
	}
}

// shelf stands in for core: it knows one skill.
type shelf struct{ corepb.PreferenceServiceClient }

const knownSkill = "0b1c2d3e-0000-4000-8000-000000000002"

func (shelf) ReadSkill(_ context.Context, in *corepb.ReadSkillRequest, _ ...grpc.CallOption) (*corepb.ReadSkillResponse, error) {
	if in.Id != knownSkill {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &corepb.ReadSkillResponse{Name: "Short note", Text: "Use three private words.", Format: "Re: [[subject]]"}, nil
}

func TestAQuestionRunsASkill(t *testing.T) {
	w := setup(t)
	close(w.e.next)
	q, thread := w.ask(`,"skillId":"` + knownSkill + `"`)
	res := w.open(w.asha, "GET", "/v1/questions/"+q+"/events", "", "")
	w.until(res, "event: end")
	res.Body.Close()
	if got := w.e.last(nil).Skill; got.Name != "Short note" || got.Text != "Use three private words." || got.Format != "Re: [[subject]]" {
		t.Errorf("the engine was given %+v", got)
	}
	// Everyone on the matter sees which skill ran, and nobody sees its words.
	w.member(w.bilal, "viewer")
	got := w.call(200, w.bilal, "GET", "/v1/threads/"+thread, "")
	if !strings.Contains(got, `"skill":{"id":"`+knownSkill+`","name":"Short note"}`) || strings.Contains(got, "private words") {
		t.Errorf("a colleague is shown %s", got)
	}
	w.call(404, w.asha, "POST", "/v1/matters/"+w.proj.String()+"/questions", `{"id":"`+uuid.NewString()+`","text":"mix","skillId":"`+uuid.NewString()+`"}`)
}
