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
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/research/internal/answer"
	"legalai.local/legalai/services/research/internal/threads"
	"legalai.local/legalai/services/research/migrations"
	"sync"
)

// engine writes one paragraph each time the test allows it.
type engine struct {
	next chan string
	gone chan error
}

func (e *engine) Run(ctx context.Context, q answer.Question, out answer.Out) (answer.Result, error) {
	for {
		select {
		case <-ctx.Done():
			e.gone <- ctx.Err()
			return answer.Result{}, ctx.Err()
		case text, more := <-e.next:
			if !more {
				return answer.Result{Outcome: answer.Answered, Removed: 1}, nil
			}
			if err := out.Paragraph(text, []answer.Source{{Kind: answer.Law, ID: "p", Title: "A v. B", Citations: []string{"INSC:1989:1"}, Paragraph: 7, Page: 3}}, ""); err != nil {
				e.gone <- err
				return answer.Result{}, err
			}
		}
	}
}

type world struct {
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
	w := &world{t: t, firm: uuid.New(), asha: uuid.New(), bilal: uuid.New(), proj: uuid.New(), e: &engine{make(chan string), make(chan error, 4)}, law: &library{}}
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
	w.svc.Activity = w.used
	w.svc.Beat = 20 * time.Millisecond
	pub, key, _ := ed25519.GenerateKey(nil)
	w.key = key
	srv := httptest.NewServer(New(w.svc, w.law, nil, nil, pub))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { c, cancel := context.WithCancel(ctx); cancel(); w.svc.Close(c) })
	w.url = srv.URL
	return w
}

// activity stands in for core's: no limit, and it keeps what it was told.
type activity struct {
	mu   sync.Mutex
	logs []string
}

func (a *activity) CheckUsage(context.Context, *corepb.CheckUsageRequest, ...grpc.CallOption) (*corepb.CheckUsageResponse, error) {
	return &corepb.CheckUsageResponse{}, nil
}

func (a *activity) LogUse(_ context.Context, in *corepb.LogUseRequest, _ ...grpc.CallOption) (*corepb.LogUseResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logs = append(a.logs, in.Action)
	return &corepb.LogUseResponse{}, nil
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
