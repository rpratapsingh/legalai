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
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/tasks"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

// skills stands in for core: it knows one.
type skills struct{ corepb.PreferenceServiceClient }

const knownSkill = "0b1c2d3e-0000-4000-8000-000000000002"

func (skills) ReadSkill(_ context.Context, in *corepb.ReadSkillRequest, _ ...grpc.CallOption) (*corepb.ReadSkillResponse, error) {
	if in.Id != knownSkill {
		return nil, status.Error(codes.NotFound, "not found")
	}
	return &corepb.ReadSkillResponse{Name: "Short note", Text: "Use three private words.", Format: "Re: [[subject]]"}, nil
}

func TestTasksAreSeenOnlyByTheirMatter(t *testing.T) {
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
	known := uuid.New()
	firm, client, matter, task, step := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	agents, err := recipes.LoadAgents()
	if err != nil {
		t.Fatal(err)
	}
	pub, key, _ := ed25519.GenerateKey(nil)
	jobs := &log{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Preferences: skills{}, Core: shelf{files: []*corepb.ReadyFile{{Id: known.String(), Name: "notice.pdf"}}}, Threads: threads{}, Law: law{}, Jobs: jobs, Agents: agents, Key: pub}))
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

	base, one := "/matters/"+matter.String(), "/tasks/"+task.String()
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

	picked := func(extra string) string {
		return `{"id":"` + uuid.NewString() + `","text":"Is it valid?"` + extra + `}`
	}
	began := len(jobs.lines)
	call(owner, 404, "POST", base+"/tasks", picked(`,"fileIds":["`+uuid.NewString()+`"]`))
	call(owner, 404, "POST", base+"/tasks", picked(`,"readThreads":["`+uuid.NewString()+`"]`))
	call(owner, 400, "POST", base+"/tasks", picked(`,"length":"endless"`))
	call(owner, 400, "POST", base+"/tasks", picked(`,"kind":"poem"`))
	if len(jobs.lines) != began {
		t.Error("work began on a choice that was refused")
	}
	chosen := `{"id":"` + uuid.NewString() + `","threadId":"` + otherThread + `","text":"Is it valid?","fileIds":["` + known.String() + `"],"readThreads":["` + otherThread + `"],"length":"long"}`
	call(owner, 202, "POST", base+"/tasks", chosen)
	if got := call(viewer, 200, "GET", base+"/threads/"+otherThread+"/tasks", ""); !strings.Contains(got, `"fileIds":["`+known.String()+`"]`) || !strings.Contains(got, `"readThreads":["`+otherThread+`"]`) || !strings.Contains(got, `"length":"long"`) {
		t.Errorf("the choice was not kept: %s", got)
	}
	call(owner, 202, "POST", base+"/tasks", picked(`,"kind":"counterview","planFirst":true,"threadId":"`+otherThread+`"`))
	if got := call(viewer, 200, "GET", base+"/threads/"+otherThread+"/tasks", ""); !strings.Contains(got, `"kind":"counterview"`) {
		t.Errorf("the kind was not kept: %s", got)
	}
	// Everyone on the matter sees which skill ran, and nobody sees its words.
	call(owner, 404, "POST", base+"/tasks", picked(`,"skillId":"`+uuid.NewString()+`"`))
	call(owner, 202, "POST", base+"/tasks", picked(`,"skillId":"`+knownSkill+`","threadId":"`+otherThread+`"`))
	if got := call(viewer, 200, "GET", base+"/threads/"+otherThread+"/tasks", ""); strings.Count(got, `"skill":{`) != 1 || !strings.Contains(got, `"skill":{"id":"`+knownSkill+`","name":"Short note"}`) || strings.Contains(got, "private words") {
		t.Errorf("the skill was not kept, or its words are shown: %s", got)
	}
	var kept string
	if err := admin.QueryRow(ctx, "SELECT skill->>'text' || (skill->>'format') FROM agents.tasks WHERE skill IS NOT NULL").Scan(&kept); err != nil || kept != "Use three private words.Re: [[subject]]" {
		t.Errorf("the work will run %q, %v", kept, err)
	}
	sql("DELETE FROM agents.tasks WHERE id<>$1", task)
	jobs.lines = jobs.lines[:began]

	say := func(number int, kind, data string) {
		sql("INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) VALUES ($1,$2,$3,$4,$5,$6,$7)", task, number, firm, matter, kind+data, kind, data)
		sql("UPDATE agents.tasks SET events=$1", number)
	}
	say(1, "note", `{"text":"Looking."}`)
	say(2, "paragraph", `{"text":"It is.","sources":[{"kind":"law","passageId":"p1","title":"A versus B","citations":["INSC:2020:1"],"decided":"2020-01-01","paragraph":1,"page":1}]}`)
	if _, err := admin.Exec(ctx, "INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) VALUES ($1,9,$2,$3,'x','paragraph','{\"text\":\"No source.\",\"sources\":[]}')", task, firm, matter); err == nil {
		t.Error("an answer without a source was stored")
	}
	sql("INSERT INTO agents.steps (id,firm_id,matter_id,task_id,turn,position,call_id,tool,input,status) VALUES ($1,$2,$3,$4,0,0,'c','ask_lawyer','{}','waiting')", step, firm, matter, task)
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

	// A plan waits for an editor, who decides once.
	plan, told := uuid.New(), len(jobs.lines)
	searches := ""
	propose := func(ok, more string) string {
		plan = uuid.New()
		sql("INSERT INTO agents.steps (id,firm_id,matter_id,task_id,turn,position,call_id,tool,input,status) VALUES ($1,$2,$3,$4,-1,(SELECT count(*) FROM agents.steps WHERE turn=-1),'p','propose_plan','{}','waiting')", plan, firm, matter, task)
		sql("INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) SELECT id, 1000+events, firm_id, matter_id, 'proposed_plan:'||$2::text, 'proposed_plan', $3::jsonb FROM agents.tasks WHERE id=$1", task, plan, `{"proposedPlan":{"id":"`+plan.String()+`","steps":["Read."],"assumptions":[],"checks":[{"text":"Room.","ok":`+ok+`}],"rules":[],"canChange":`+more+searches+`}}`)
		sql("UPDATE agents.tasks SET status='waiting', events=events+1, waiting_since=now()-interval '2 hours'")
		return `{"planId":"` + plan.String() + `","how":`
	}
	before := one + "/plan"
	decide := propose("false", "false")
	call(stranger, 404, "POST", before, decide+`"reject"}`)
	call(viewer, 404, "POST", before, decide+`"reject"}`)
	if got := call(owner, 200, "GET", "/waiting", ""); !strings.Contains(got, "A plan waits for you: Is the notice valid?") {
		t.Errorf("the plan is not among what waits: %s", got)
	}
	call(owner, 404, "POST", one+"/replies", `{"questionId":"`+plan.String()+`","text":"Yes"}`) // no way round the checks
	call(owner, 400, "POST", before, decide+`"approve"}`)                                       // a check fails
	call(owner, 400, "POST", before, decide+`"change","text":"Less."}`)                         // changed often enough
	call(owner, 400, "POST", before, decide+`"later"}`)
	if len(jobs.lines) != told {
		t.Error("the work went on although nothing was decided")
	}
	sql("UPDATE agents.tasks SET status='stopped'")
	call(owner, 404, "POST", before, decide+`"reject"}`)
	sql("UPDATE agents.tasks SET status='waiting'")
	call(owner, 202, "POST", before, decide+`"reject"}`)
	call(owner, 404, "POST", before, decide+`"reject"}`)
	decide = propose("true", "true")
	call(owner, 400, "POST", before, decide+`"change","text":" "}`)
	call(owner, 202, "POST", before, decide+`"change","text":"Less."}`)
	searches = `,"searches":[{"id":"s1","source":"k","sourceName":"K","court":"sc","courtName":"SC","words":"limitation for loans","takenOut":[]}]`
	decide = propose("true", "true")
	for _, bad := range []string{`"reject","searches":[{"id":"s1","words":"x y"}]}`, `"approve","searches":[{"id":"s2","words":"x y"}]}`, `"approve","searches":[{"id":"s1","words":" "}]}`,
		`"approve","searches":[{"id":"s1","words":"` + strings.Repeat("a ", 17) + `"}]}`, `"approve","searches":[{"id":"s1","words":"x y"},{"id":"s1","words":"z"}]}`} {
		call(owner, 400, "POST", before, decide+bad)
	}
	call(owner, 202, "POST", before, decide+`"approve","searches":[{"id":"s1","words":"limitation  for old loans"}]}`)
	if got := call(owner, 200, "GET", list, ""); !strings.Contains(got, `"searches":[{"id":"s1","words":"limitation for old loans"}]`) {
		t.Errorf("the approved words are not kept: %s", got)
	}
	if got := call(viewer, 200, "GET", list, ""); !strings.Contains(got, `"planDecision":{"how":"change","text":"Less."}`) || !strings.Contains(got, `"kind":"answer"`) {
		t.Errorf("the list gave %s", got)
	}
	var waited int
	if err := admin.QueryRow(ctx, "SELECT extract(hour FROM waited)::int FROM agents.tasks WHERE id=$1", task).Scan(&waited); err != nil || waited != 6 {
		t.Errorf("it waited %d hours, %v", waited, err)
	}
	sql("DELETE FROM agents.events WHERE kind IN ('proposed_plan','plan_decision')")
	sql("DELETE FROM agents.steps WHERE turn=-1")
	sql("UPDATE agents.tasks SET events=5, waited='0'")
	jobs.lines = jobs.lines[:told]

	part := uuid.New()
	sql("INSERT INTO agents.task_parts (id,firm_id,matter_id,task_id,step_id,position,file_id,title,covers,current) VALUES ($1,$2,$3,$4,$5,0,$1,'notice.pdf','What is due?',$1)", part, firm, matter, task, step)
	sql("INSERT INTO agents.part_versions (id,firm_id,matter_id,part_id,kind,status) VALUES ($1,$2,$3,$1,'first','reported')", part, firm, matter)
	sql(`INSERT INTO agents.part_points (version_id,number,firm_id,matter_id,body,sources) VALUES ($1,1,$2,$3,'Fifteen days.','[{"kind":"file","passageId":"p","title":"notice.pdf","citations":[],"decided":"","paragraph":0,"page":1}]')`, part, firm, matter)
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
	for _, q := range []string{"Write a letter to the supplier as a Word file", "Please draft a reply to their notice, without a template", "Prepare a legal notice in Word"} {
		if recipeFor(q) != tasks.Document {
			t.Errorf("%q does not write a document", q)
		}
	}
	if q := "Check the agreement against our playbook and write a letter as a Word file"; recipeFor(q) != documents {
		t.Errorf("%q does not check the contract", q)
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
