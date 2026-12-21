package api

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

func TestTasksAreSeenOnlyByTheirMatter(t *testing.T) {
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
	firm, client, project, task, step := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.users (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.projects (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", project, firm, client)
	sql("INSERT INTO core.project_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, project, owner, viewer)
	agents, err := recipes.LoadAgents()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Core: core{}, Threads: threads{}, Law: law{}, Jobs: jobs, Agents: agents, Key: pub}))
	t.Cleanup(srv.Close)
	send := func(who uuid.UUID, method, path, body, last string) *http.Response {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		if last != "" {
			r.Header.Set("Last-Event-ID", last)
		}
		token, _ := authz.Issue(key, firm, who, time.Now())
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		res := send(who, method, path, body, "")
		defer res.Body.Close()
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Errorf("%s %s answered %d, want %d: %s", method, path, res.StatusCode, want, b)
		}
		return string(b)
	}

	base, one := "/projects/"+project.String(), "/tasks/"+task.String()
	start := `{"id":"` + task.String() + `","text":"Is the notice valid?"}`
	call(stranger, 404, "POST", base+"/tasks", start)
	call(viewer, 404, "POST", base+"/tasks", start)
	if len(jobs.lines) != 0 {
		t.Fatal("work began for someone who may not edit")
	}
	call(owner, 400, "POST", base+"/tasks", `{"id":"`+task.String()+`","text":"  "}`)
	for range 2 {
		if got := call(owner, 202, "POST", base+"/tasks", start); !strings.Contains(got, `"threadId":"`+task.String()+`"`) {
			t.Errorf("a new thread should take the task's id: %s", got)
		}
	}

	say := func(number int, kind, data string) {
		sql("INSERT INTO agents.events (task_id,number,firm_id,project_id,key,kind,data) VALUES ($1,$2,$3,$4,$5,$6,$7)", task, number, firm, project, kind+data, kind, data)
		sql("UPDATE agents.tasks SET events=$1", number)
	}
	say(1, "note", `{"text":"Looking."}`)
	say(2, "paragraph", `{"text":"It is.","sources":[{"kind":"law","passageId":"p1","title":"A versus B","citations":["INSC:2020:1"],"decided":"2020-01-01","paragraph":1,"page":1}]}`)
	if _, err := admin.Exec(ctx, "INSERT INTO agents.events (task_id,number,firm_id,project_id,key,kind,data) VALUES ($1,9,$2,$3,'x','paragraph','{\"text\":\"No source.\",\"sources\":[]}')", task, firm, project); err == nil {
		t.Error("an answer without a source was stored")
	}
	sql("INSERT INTO agents.steps (id,firm_id,project_id,task_id,turn,position,call_id,tool,input,status) VALUES ($1,$2,$3,$4,0,0,'c','ask_lawyer','{}','waiting')", step, firm, project, task)
	say(3, "question", `{"question":{"id":"`+step.String()+`","text":"By post?","choices":[]}}`)
	sql("UPDATE agents.tasks SET status='waiting'")

	list := base + "/threads/" + task.String() + "/tasks"
	for _, who := range []uuid.UUID{owner, viewer} {
		if got := call(who, 200, "GET", list, ""); !strings.Contains(got, `"later":{"checked":true,"confirmed":false,"kind":"doubted"}`) || !strings.Contains(got, `"text":"By post?"`) {
			t.Errorf("the list gave %s", got)
		}
		call(who, 200, "GET", "/steps/"+step.String(), "")
	}
	waits := func(who uuid.UUID) bool { return strings.Contains(call(who, 200, "GET", "/waiting", ""), "By post?") }
	if !waits(owner) || waits(viewer) || waits(stranger) {
		t.Error("the question waits for the wrong people")
	}
	reply, message := `{"questionId":"`+step.String()+`","text":"Yes"}`, `{"id":"`+uuid.NewString()+`","text":"Also the dates."}`
	for _, path := range []string{list, one + "/events", "/steps/" + step.String()} {
		call(stranger, 404, "GET", path, "")
	}
	for _, who := range []uuid.UUID{viewer, stranger} {
		call(who, 404, "POST", one+"/stop", "")
		call(who, 404, "POST", one+"/replies", reply)
		call(who, 404, "POST", one+"/messages", message)
	}
	call(owner, 404, "POST", one+"/messages", message) // it waits for a reply, not a message
	call(owner, 202, "POST", one+"/replies", reply)
	call(owner, 404, "POST", one+"/replies", reply) // one reply only
	call(owner, 202, "POST", one+"/messages", message)
	call(owner, 202, "POST", one+"/stop", "")
	if got := strings.Join(jobs.lines, " "); got != "task task tell replied tell stop" {
		t.Errorf("the job was told %q", got)
	}

	part := uuid.New()
	sql("INSERT INTO agents.task_parts (id,firm_id,project_id,task_id,step_id,position,document_id,title,covers,current) VALUES ($1,$2,$3,$4,$5,0,$1,'notice.pdf','What is due?',$1)", part, firm, project, task, step)
	sql("INSERT INTO agents.part_versions (id,firm_id,project_id,part_id,kind,status) VALUES ($1,$2,$3,$1,'first','reported')", part, firm, project)
	sql(`INSERT INTO agents.part_points (version_id,number,firm_id,project_id,body,sources) VALUES ($1,1,$2,$3,'Fifteen days.','[{"kind":"file","passageId":"p","title":"notice.pdf","citations":[],"decided":"","paragraph":0,"page":1}]')`, part, firm, project)
	at, work := "/parts/"+part.String(), base+"/work"
	for _, who := range []uuid.UUID{owner, viewer} {
		if got := call(who, 200, "GET", at, ""); !strings.Contains(got, "Fifteen days.") || !strings.Contains(got, `"current":"`+part.String()) {
			t.Errorf("the part gave %s", got)
		}
		if got := call(who, 200, "GET", work, ""); !strings.Contains(got, `"parts":1,"partsOver":1`) {
			t.Errorf("the work list gave %s", got)
		}
	}
	first := `{"id":"` + uuid.NewString() + `","kind":"improve","text":"Look at the dates."}`
	call(stranger, 404, "GET", at, "")
	call(stranger, 404, "GET", work, "")
	call(stranger, 404, "POST", at+"/versions", first)
	call(viewer, 404, "POST", at+"/versions", first)
	call(owner, 400, "POST", at+"/versions", `{"id":"`+uuid.NewString()+`","kind":"first","text":"x"}`)
	call(owner, 202, "POST", at+"/versions", first)
	call(owner, 202, "POST", at+"/versions", first) // the same one again
	call(owner, 400, "POST", at+"/versions", `{"id":"`+uuid.NewString()+`","kind":"question","text":"And costs?"}`)
	if got := strings.Join(jobs.lines, " "); got != "task task tell replied tell stop part part" {
		t.Errorf("the job was told %q", got)
	}

	// A browser that comes back gets only what is new, and then the end.
	res := send(owner, "GET", one+"/events", "", "3")
	defer res.Body.Close()
	var got []string
	lines := bufio.NewScanner(res.Body)
	for lines.Scan() {
		l := lines.Text()
		if strings.HasPrefix(l, "id: ") || strings.HasPrefix(l, "event: ") {
			got = append(got, l)
		}
		if l == "id: 5" {
			sql("UPDATE agents.tasks SET status='answered', finished_at=now()")
		}
	}
	if s := strings.Join(got, " "); s != "id: 4 event: change id: 5 event: change event: end" {
		t.Errorf("streamed %q", s)
	}
	call(owner, 404, "POST", one+"/stop", "")
	call(owner, 404, "POST", one+"/messages", message)
	sql("UPDATE agents.tasks SET status='working', events=0, finished_at=NULL, created_at=now()-interval '1 hour'")
	if got := call(owner, 200, "GET", list, ""); !strings.Contains(got, "did not start") {
		t.Errorf("a lost start still looks busy: %s", got)
	}
}

// Every question of the evaluation set goes to the general assistant, so the
// tools for documents cannot change how those are answered.
func TestOnlyRequestsForADocumentGetItsTools(t *testing.T) {
	raw, err := os.ReadFile("../../../../evals/agent.yaml")
	if err != nil {
		t.Fatal(err)
	}
	var set struct {
		Tasks []struct {
			Ask string `yaml:"ask"`
		} `yaml:"tasks"`
	}
	if err := yaml.Unmarshal(raw, &set); err != nil || len(set.Tasks) < 10 {
		t.Fatalf("%d tasks, %v", len(set.Tasks), err)
	}
	ordinary := []string{"Who wrote the letter to the factory?", "When was the agreement written?", "Does the contract cap liability?", "The other side's draft agreement is dated when?", "What did the notice say about the lease?", "Who had to prepare the accounts?"}
	for _, x := range set.Tasks {
		ordinary = append(ordinary, x.Ask)
	}
	for _, q := range ordinary {
		if recipeFor(q) != assistant {
			t.Errorf("%q got the tools for documents", q)
		}
	}
	for _, q := range []string{"Draft a notice to the tenant for the unpaid rent.", "Please write a reply to the bank's letter", "Check this supply agreement against our playbook", "Review the contract and mark it up", "Find the facts and then prepare a legal notice", "Can you draw up a lease?"} {
		if recipeFor(q) != documents {
			t.Errorf("%q did not get the tools for documents", q)
		}
	}
	known, err := recipes.LoadAgents()
	if err != nil || known[documents].Version < 1 {
		t.Fatalf("%v", err)
	}
	for _, name := range known[assistant].Tools {
		if strings.Contains(name, "library") || name == "propose_draft" || name == "propose_contract_review" {
			t.Errorf("the general assistant has %s", name)
		}
	}
}
