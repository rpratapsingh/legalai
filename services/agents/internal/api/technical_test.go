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

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/agents/migrations"
	coredb "legalai.local/legalai/services/core/migrations"
)

type gatewayFigures struct{ mpb.RecordServiceClient }

func (gatewayFigures) SumWork(_ context.Context, in *mpb.SumWorkRequest, _ ...grpc.CallOption) (*mpb.SumWorkResponse, error) {
	return &mpb.SumWorkResponse{Stages: []*mpb.WorkStage{{Work: in.Works[0], Job: "agent_lead", Model: "m", Calls: 4, Unpriced: 4}}}, nil
}

func TestAnAdminSeesWhatATaskTookAndNoneOfItsWords(t *testing.T) {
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
	firm, client, matter, task := uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, boss := uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email,is_admin) VALUES ($1,$3,'o@example.test',false),($2,$3,'b@example.test',true)", owner, boss, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", firm, matter, owner)
	sql("INSERT INTO agents.tasks (id,firm_id,matter_id,thread_id,started_by,body,confirmed,status,turns,removed,recipe,recipe_version) VALUES ($1,$2,$3,$1,$4,'zebra request',false,'answered',3,1,'assistant',1)", task, firm, matter, owner)
	for i, s := range [][2]string{{"search_files", "done"}, {"search_files", "failed"}, {"zebra_from_the_file", "failed"}, {"propose_plan", "done"}} {
		sql("INSERT INTO agents.steps (id,firm_id,matter_id,task_id,turn,position,call_id,tool,input,status) VALUES ($1,$2,$3,$4,0,$5,'c',$6,'{\"query\":\"zebra\"}',$7)", uuid.New(), firm, matter, task, i, s[0], s[1])
	}
	sql(`INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) VALUES ($1,1,$2,$3,'a','second_reading','{"secondReading":{"state":"done","checked":4,"repaired":2,"removed":1}}'),($1,2,$2,$3,'b','note','{"text":"zebra note"}')`, task, firm, matter)

	pub, key, _ := ed25519.GenerateKey(nil)
	srv := httptest.NewServer(New(Needs{DB: db, Records: gatewayFigures{}, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, query string) (got TechnicalTasks) {
		t.Helper()
		r, _ := http.NewRequest(http.MethodGet, srv.URL+"/v1/technical/tasks"+query, nil)
		token, _ := authz.Issue(key, firm, who, time.Now())
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		raw, _ := io.ReadAll(res.Body)
		if res.StatusCode != want || strings.Contains(string(raw), "zebra") {
			t.Fatalf("answered %d: %s", res.StatusCode, raw)
		}
		if want == http.StatusOK {
			if err := json.Unmarshal(raw, &got); err != nil {
				t.Fatal(err)
			}
		}
		return got
	}
	call(owner, 404, "")
	call(uuid.New(), 404, "")
	got := call(boss, 200, "")
	if len(got.Tasks) != 1 || got.More || !got.Figures {
		t.Fatalf("got %+v", got)
	}
	one := got.Tasks[0]
	if one.Matter != "P" || one.Person != "o@example.test" || one.Turns != 3 || one.Removed != 1 || one.Repaired != 2 || len(one.Stages) != 1 || one.Stages[0].Unpriced != 4 {
		t.Errorf("the task: %+v", one)
	}
	used := map[string]ToolUse{}
	for _, u := range one.Tools {
		used[u.Tool] = u
	}
	if len(used) != 3 || used["search_files"].Calls != 2 || used["search_files"].Failed != 1 || used["unknown"].Failed != 1 || used["propose_plan"].Calls != 1 {
		t.Errorf("its tools: %+v", one.Tools)
	}
	// Stopped while the lawyer was still deciding: the hour it was open is waiting, not work.
	sql("UPDATE agents.tasks SET waited='1 minute', finished_at=created_at+interval '2 hours', waiting_since=created_at+interval '1 hour' WHERE id=$1", task)
	if got := call(boss, 200, "").Tasks[0].WaitedSeconds; got != 3660 {
		t.Errorf("it waited %d seconds", got)
	}
	if n := len(call(boss, 200, "?state=failed").Tasks); n != 0 {
		t.Errorf("%d failed", n)
	}
	sql("INSERT INTO core.ethical_walls (id,firm_id,client_id,person_id,reason,created_by) VALUES ($1,$2,$3,$4,'conflict',$4)", uuid.New(), firm, client, boss)
	if one := call(boss, 200, "").Tasks[0]; !one.Restricted || one.Matter != "" || one.Client != "" {
		t.Errorf("behind a wall: %+v", one)
	}
	var columns string
	if err := admin.QueryRow(ctx, "SELECT string_agg(attname, ' ' ORDER BY attrelid, attnum) FROM pg_attribute WHERE attrelid IN ('agents.admin_tasks'::regclass, 'agents.admin_task_tools'::regclass, 'agents.admin_task_repairs'::regclass) AND attnum>0").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if want := "id at finished_at waited state who restricted matter client turns removed task_id tool calls failed task_id repaired"; columns != want {
		t.Errorf("the views hold %q", columns)
	}
}
