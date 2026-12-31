package api

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/internal/jobs"
	"legalai.local/legalai/services/core/internal/outside"
	"legalai.local/legalai/services/core/migrations"
)

const right = "Correct-Horse-9 ₹"

// unlocker knows one password. It says what ingest would say.
type unlocker struct {
	mu     sync.Mutex
	calls  int
	broken bool
}

func (u *unlocker) Unlock(_ context.Context, in *ipb.UnlockRequest, _ ...grpc.CallOption) (*ipb.UnlockResponse, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.calls++
	switch {
	case u.broken:
		return nil, status.Error(codes.Unavailable, "try again")
	case in.Password == right:
		return &ipb.UnlockResponse{Outcome: ipb.Outcome_OUTCOME_UNLOCKED, Bytes: 777}, nil
	case in.Password == "opens but damaged":
		return &ipb.UnlockResponse{Outcome: ipb.Outcome_OUTCOME_UNREADABLE}, nil
	}
	return &ipb.UnlockResponse{Outcome: ipb.Outcome_OUTCOME_WRONG_PASSWORD}, nil
}

// queue is Temporal, remembering everything it is told.
type queue struct {
	client.Client
	told []any
	err  error
}

func (q *queue) ExecuteWorkflow(_ context.Context, o client.StartWorkflowOptions, name any, args ...any) (client.WorkflowRun, error) {
	q.told = append(q.told, o, name, args)
	return nil, q.err
}

type searcher struct {
	spb.SearchServiceClient
	passages []*spb.Passage
	asked    *spb.SearchMatterRequest
	pages    []*spb.CorrectPageRequest
	broken   bool
}

func (s *searcher) CorrectPage(_ context.Context, in *spb.CorrectPageRequest, _ ...grpc.CallOption) (*spb.CorrectPageResponse, error) {
	if s.broken {
		return nil, status.Error(codes.Unavailable, "down")
	}
	s.pages = append(s.pages, in)
	out := &spb.CorrectPageResponse{}
	for _, c := range in.Corrections {
		out.Applied = append(out.Applied, c.ReadAs != "twice 40")
	}
	return out, nil
}

func (s *searcher) SearchMatter(_ context.Context, in *spb.SearchMatterRequest, _ ...grpc.CallOption) (*spb.SearchMatterResponse, error) {
	if s.asked = in; s.passages == nil {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &spb.SearchMatterResponse{Passages: s.passages, KeywordOnly: true}, nil
}
func (s *searcher) GetContext(context.Context, *spb.GetContextRequest, ...grpc.CallOption) (*spb.GetContextResponse, error) {
	return &spb.GetContextResponse{Passages: s.passages}, nil
}

// vault is one firm: Asha owns two matters, Vera may look at the first, and
// Bilal is a colleague outside both.
type vault struct {
	t                 *testing.T
	admin             *pgx.Conn
	h                 http.Handler
	key               ed25519.PrivateKey
	firm              uuid.UUID
	asha, vera, bilal uuid.UUID
	matter, other     string
	unlock            *unlocker
	search            *searcher
	temporal          *queue
	word              *wordReader
	db                *firmdb.DB
}

// wordReader gives a Word file in two answers.
type wordReader struct {
	ipb.WordServiceClient
	outcome ipb.WordOutcome
	asked   int
}

func (w *wordReader) ReadParagraphs(_ context.Context, in *ipb.ReadParagraphsRequest, _ ...grpc.CallOption) (*ipb.ReadParagraphsResponse, error) {
	w.asked++
	if w.outcome != ipb.WordOutcome_WORD_OUTCOME_DONE {
		return &ipb.ReadParagraphsResponse{Outcome: w.outcome}, nil
	}
	body := ipb.WordPlace_WORD_PLACE_BODY
	if in.From <= 1 {
		return &ipb.ReadParagraphsResponse{Outcome: w.outcome, Paragraphs: []*ipb.WordParagraph{{Number: 1, Text: "Facts", Heading: 1, Place: body}}, Next: 2}, nil
	}
	return &ipb.ReadParagraphsResponse{Outcome: w.outcome, Paragraphs: []*ipb.WordParagraph{{Number: 2, Text: "The rent is due.", Place: body}}}, nil
}

func newVault(t *testing.T) *vault {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := firmdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	v := &vault{db: db, t: t, firm: uuid.New(), asha: uuid.New(), vera: uuid.New(), bilal: uuid.New(), unlock: &unlocker{}, search: &searcher{}, temporal: &queue{}, word: &wordReader{outcome: ipb.WordOutcome_WORD_OUTCOME_DONE}}
	if v.admin, err = pgx.Connect(ctx, adminURL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { v.admin.Close(ctx) })
	v.sql("INSERT INTO core.firms VALUES ($1,'F')", v.firm)
	for name, id := range map[string]uuid.UUID{"asha": v.asha, "vera": v.vera, "bilal": v.bilal} {
		v.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,$3)", id, v.firm, name+"@example.test")
	}
	customer := uuid.New()
	v.sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", customer, v.firm, v.asha)
	matter := func() string {
		id := uuid.New()
		v.sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", id, v.firm, customer)
		v.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", v.firm, id, v.asha)
		return id.String()
	}
	v.matter, v.other = matter(), matter()
	v.sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", v.firm, v.matter, v.vera)
	var pub ed25519.PublicKey
	pub, v.key, _ = ed25519.GenerateKey(nil)
	v.h = New(db, &fakes{}, jobs.Starter{Temporal: v.temporal}, v.search, v.unlock, v.word, nil, &outside.Gate{DB: db, Files: v.search}, nil, pub)
	return v
}

func (v *vault) sql(q string, a ...any) {
	v.t.Helper()
	if _, err := v.admin.Exec(context.Background(), q, a...); err != nil {
		v.t.Fatal(err)
	}
}

func (v *vault) call(person uuid.UUID, method, path, body string) (int, string) {
	if !strings.HasPrefix(path, "/") { // most of these tests are about one matter
		path = "/matters/" + path
	}
	r := httptest.NewRequest(method, "/v1"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	token, _ := authz.Issue(v.key, v.firm, person, time.Now())
	r.Header.Set(authz.Header, token)
	w := httptest.NewRecorder()
	v.h.ServeHTTP(w, r)
	return w.Code, w.Body.String()
}

func (v *vault) ok(code int, person uuid.UUID, method, path, body string) string {
	v.t.Helper()
	got, b := v.call(person, method, path, body)
	if got != code {
		v.t.Fatalf("%s %s: got %d %s, want %d", method, path, got, b, code)
	}
	return b
}

func (v *vault) file(matter, name, state string) string {
	id := uuid.NewString()
	v.sql("INSERT INTO core.files (id,firm_id,matter_id,name,bytes,status,uploaded_by) VALUES ($1,$2,$3,$4,10,$5,$6)", id, v.firm, matter, name, state, v.asha)
	return id
}

func (v *vault) folder(matter, name string) string {
	v.t.Helper()
	var f Folder
	_ = json.Unmarshal([]byte(v.ok(201, v.asha, "POST", matter+"/folders", `{"name":"`+name+`"}`)), &f)
	return f.Id.String()
}

func (v *vault) one(q string, a ...any) (out string) {
	v.t.Helper()
	if err := v.admin.QueryRow(context.Background(), q, a...).Scan(&out); err != nil {
		v.t.Fatal(err)
	}
	return out
}

func TestFoldersFollowTheMatter(t *testing.T) {
	v := newVault(t)
	list, pleadings := v.matter+"/folders", v.folder(v.matter, "Pleadings")
	at := list + "/" + pleadings
	v.ok(409, v.asha, "POST", list, `{"name":" pleadings "}`)
	v.ok(400, v.asha, "POST", list, `{"name":"   "}`)
	orders := v.folder(v.matter, "Orders")
	v.ok(409, v.asha, "PUT", list+"/"+orders, `{"name":"PLEADINGS"}`)
	v.ok(204, v.asha, "PUT", at, `{"name":"Pleadings and replies"}`)

	if b := v.ok(200, v.vera, "GET", list, ""); !strings.Contains(b, "Pleadings and replies") {
		t.Errorf("a viewer cannot see the folders: %s", b)
	}
	doc := v.file(v.matter, "plaint.pdf", "ready")
	move := func(folder string, docs ...string) string {
		in := map[string]any{"fileIds": docs}
		if folder != "" {
			in["folderId"] = folder
		}
		b, _ := json.Marshal(in)
		return string(b)
	}
	for name, who := range map[string]uuid.UUID{"viewer": v.vera, "colleague outside the matter": v.bilal} {
		for _, c := range [][3]string{{"POST", list, `{"name":"x"}`}, {"PUT", at, `{"name":"x"}`}, {"DELETE", at, ""}, {"POST", v.matter + "/files/move", move(pleadings, doc)}} {
			if code, b := v.call(who, c[0], c[1], c[2]); code != 404 {
				t.Errorf("%s, %s %s: got %d %s, want 404", name, c[0], c[1], code, b)
			}
		}
	}
	hidden, missing := v.ok(404, v.bilal, "GET", list, ""), v.ok(404, v.bilal, "GET", uuid.NewString()+"/folders", "")
	if hidden != missing {
		t.Error("a hidden matter can be told apart from one that does not exist")
	}

	v.ok(204, v.asha, "POST", v.matter+"/files/move", move(pleadings, doc))
	if b := v.ok(200, v.vera, "GET", v.matter+"/files", ""); !strings.Contains(b, `"folderId":"`+pleadings+`"`) {
		t.Errorf("the file did not move: %s", b)
	}
	v.ok(409, v.asha, "DELETE", at, "")

	// Another matter of the same person: its folders and files stay apart.
	foreign, stray := v.folder(v.other, "Elsewhere"), v.file(v.other, "other.pdf", "ready")
	v.ok(404, v.asha, "POST", v.matter+"/files/move", move(foreign, doc))
	v.ok(404, v.asha, "POST", v.matter+"/files/move", move(orders, doc, stray))
	v.ok(404, v.asha, "DELETE", list+"/"+foreign, "")
	v.ok(404, v.asha, "POST", v.matter+"/files", `{"name":"x.pdf","bytes":1,"folderId":"`+foreign+`"}`)
	if got := v.one("SELECT folder_id::text FROM core.files WHERE id=$1", doc); got != pleadings {
		t.Errorf("half of a refused move was kept: the file is in %s", got)
	}

	v.ok(204, v.asha, "POST", v.matter+"/files/move", move("", doc))
	v.ok(204, v.asha, "DELETE", at, "")
	v.ok(201, v.asha, "POST", v.matter+"/files", `{"name":"x.pdf","bytes":1,"folderId":"`+orders+`"}`)
	if got := v.one("SELECT string_agg(DISTINCT action, ' ' ORDER BY action) FROM core.activity"); got != "file.added file.moved folder.created folder.deleted folder.renamed" {
		t.Errorf("audit list: %s", got)
	}
	v.sql("UPDATE core.matters SET status='closed' WHERE id=$1", v.matter)
	v.ok(404, v.asha, "POST", list, `{"name":"Late"}`)
}

func TestOpeningAndFindingFiles(t *testing.T) {
	v := newVault(t)
	pdf, word, busy := v.file(v.matter, "a.pdf", "ready"), v.file(v.matter, "b.DOCX", "ready"), v.file(v.matter, "c.pdf", "reading")
	link := func(id string) string { return v.matter + "/files/" + id + "/link" }
	place := v.firm.String() + "/" + v.matter + "/"
	if b := v.ok(200, v.vera, "POST", link(pdf), ""); !strings.Contains(b, "get "+place+pdf+"/original") || !strings.Contains(b, `"kind":"pdf"`) {
		t.Errorf("pdf link: %s", b)
	}
	if b := v.ok(200, v.vera, "POST", link(word), ""); !strings.Contains(b, place+word+"/text.json") || !strings.Contains(b, `"kind":"text"`) {
		t.Errorf("word link: %s", b)
	}
	if b := v.ok(200, v.vera, "POST", link(word)+"?save=true", ""); !strings.Contains(b, place+word+"/original") || !strings.Contains(b, `"kind":"word"`) {
		t.Errorf("saving a word file: %s", b)
	}
	v.ok(404, v.bilal, "POST", link(word)+"?save=true", "")
	v.ok(404, v.asha, "POST", link(busy)+"?save=true", "")
	template := func(id string) string { return v.matter + "/files/" + id + "/template" }
	if b := v.ok(200, v.vera, "GET", template(word), ""); !strings.Contains(b, `"heading":"Facts"`) || !strings.Contains(b, "The rent is due.") || v.word.asked != 2 {
		t.Errorf("a template: %s, asked %d times", b, v.word.asked)
	}
	format := func(id string) string { return v.matter + "/files/" + id + "/format" }
	if b := v.ok(200, v.vera, "GET", format(word), ""); !strings.Contains(b, "The rent is due.") || !strings.Contains(b, `"hindi":false`) {
		t.Errorf("a format: %s", b)
	}
	v.ok(404, v.bilal, "GET", format(word), "")
	v.ok(404, v.asha, "GET", v.other+"/files/"+word+"/format", "")
	v.ok(422, v.asha, "GET", format(pdf), "")
	v.word.asked = 2
	v.ok(404, v.bilal, "GET", template(word), "")
	v.ok(404, v.asha, "GET", v.other+"/files/"+word+"/template", "")
	v.ok(422, v.asha, "GET", template(pdf), "")
	if v.word.asked != 2 {
		t.Error("a file was opened for nothing")
	}
	v.word.outcome = ipb.WordOutcome_WORD_OUTCOME_UNREADABLE
	if b := v.ok(422, v.asha, "GET", template(word), ""); !strings.Contains(b, "unreadable") {
		t.Errorf("a damaged file: %s", b)
	}
	v.ok(404, v.asha, "POST", link(busy), "")
	v.ok(404, v.bilal, "POST", link(pdf), "")
	v.ok(404, v.asha, "POST", v.other+"/files/"+pdf+"/link", "")

	look := v.matter + "/files/search"
	v.ok(404, v.bilal, "POST", look, `{"query":"notice"}`) // search itself says not found
	passage := uuid.NewString()
	v.search.passages = []*spb.Passage{{Id: uuid.NewString(), FileId: pdf, FileName: "a.pdf", Page: 2, Text: "before"}, {Id: passage, FileId: pdf, FileName: "a.pdf", Page: 3, Text: "sixty days"}}
	if b := v.ok(200, v.vera, "POST", look, `{"query":" notice period "}`); !strings.Contains(b, `"page":3`) || !strings.Contains(b, `"keywordOnly":true`) || v.search.asked.Query != "notice period" || v.search.asked.MatterId != v.matter {
		t.Errorf("search: %s, asked %v", b, v.search.asked)
	}
	v.ok(400, v.asha, "POST", look, `{"query":"  "}`)
	if b := v.ok(200, v.vera, "GET", v.matter+"/passages/"+passage, ""); !strings.Contains(b, `"page":3`) || !strings.Contains(b, pdf) || !strings.Contains(b, "sixty days") {
		t.Errorf("passage: %s", b)
	}
	v.ok(404, v.asha, "GET", v.other+"/passages/"+passage, "") // right person, wrong matter
	v.ok(404, v.asha, "GET", v.matter+"/passages/"+uuid.NewString(), "")
}

func TestPasswords(t *testing.T) {
	v := newVault(t)
	var logged bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logged, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(before) })

	doc := v.file(v.matter, "locked.pdf", "needs_password")
	at := v.matter + "/files/" + doc + "/unlock"
	body := func(password string) string { b, _ := json.Marshal(Unlock{Password: password}); return string(b) }
	var answers strings.Builder
	try := func(code int, person uuid.UUID, password string) string {
		t.Helper()
		b := v.ok(code, person, "POST", at, body(password))
		answers.WriteString(b)
		return b
	}
	try(404, v.vera, right)
	try(404, v.bilal, right)
	if v.unlock.calls != 0 {
		t.Fatal("a password was tried for someone who may not unlock")
	}
	v.ok(400, v.asha, "POST", at, `{"password":""}`)
	if b := try(422, v.asha, "Wrong-Guess-1"); !strings.Contains(b, `"triesLeft":4`) || !strings.Contains(b, `"wrong_password"`) {
		t.Errorf("first wrong password: %s", b)
	}
	if b := try(422, v.asha, "opens but damaged"); !strings.Contains(b, `"unreadable"`) {
		t.Errorf("damaged file: %s", b)
	}
	// Ten at once: only the three that are left reach the file.
	var wait sync.WaitGroup
	for range 10 {
		wait.Go(func() { v.call(v.asha, "POST", at, body("Wrong-Guess-2")) })
	}
	wait.Wait()
	if v.unlock.calls != 5 {
		t.Errorf("%d tries reached the file, want 5", v.unlock.calls)
	}
	if b := try(429, v.asha, right); !strings.Contains(b, `"minutes":15`) || v.unlock.calls != 5 {
		t.Errorf("the limit let a try through: %s, %d calls", b, v.unlock.calls)
	}
	v.sql("UPDATE core.files SET password_tries_from = now() - interval '16 minutes' WHERE id=$1", doc)
	v.unlock.broken = true
	try(500, v.asha, right)
	v.unlock.broken = false
	try(202, v.asha, right)
	if got := v.one("SELECT concat_ws(' ', status, bytes, password_tries, unlocked_by=$2) FROM core.files WHERE id=$1", doc, v.asha); got != "checking 777 0 t" {
		t.Errorf("after the right password: %s", got)
	}
	try(404, v.asha, right) // nothing left to unlock

	if sent, _ := json.Marshal(v.temporal.told); len(v.temporal.told) != 3 || !strings.Contains(string(sent), doc) {
		t.Errorf("jobs: %s", sent)
	}
	v.sql("CREATE TEMP TABLE seen (body text)")
	v.sql(`DO $$ DECLARE r record; BEGIN FOR r IN SELECT schemaname s, tablename n FROM pg_tables WHERE schemaname = 'core' LOOP
		EXECUTE format('INSERT INTO seen SELECT t::text FROM %I.%I t', r.s, r.n); END LOOP; END $$`)
	places := map[string]string{"the log": logged.String(), "a job": fmt.Sprintf("%#v", v.temporal.told), "an answer": answers.String(), "a table": v.one("SELECT string_agg(body, ' ') FROM seen")}
	if !strings.Contains(places["a table"], "locked.pdf") || logged.Len() == 0 {
		t.Fatal("the places to look in are empty, so finding nothing proves nothing")
	}
	for place, text := range places {
		for _, secret := range []string{right, "Correct-Horse", "Wrong-Guess", "opens but damaged"} {
			if strings.Contains(text, secret) {
				t.Errorf("a password is in %s", place)
			}
		}
	}
}

func TestALostStartAsksForThePasswordAgain(t *testing.T) {
	v := newVault(t)
	v.temporal.err = errors.New("no queue")
	doc := v.file(v.matter, "locked.pdf", "needs_password")
	body, _ := json.Marshal(Unlock{Password: right})
	v.ok(500, v.asha, "POST", v.matter+"/files/"+doc+"/unlock", string(body))
	if got := v.one("SELECT status FROM core.files WHERE id=$1", doc); got != "needs_password" {
		t.Errorf("the file is stuck at %s", got)
	}
}
