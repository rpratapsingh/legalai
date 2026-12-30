package api

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	apb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"

	"legalai.local/legalai/services/agents/internal/facts"
	"legalai.local/legalai/services/agents/migrations"
)

type factCore struct {
	core
	ready []*corepb.ReadyFile
	spent bool
}

func (c *factCore) CheckLimit(context.Context, *corepb.CheckLimitRequest, ...grpc.CallOption) (*corepb.CheckLimitResponse, error) {
	if c.spent {
		return nil, errors.New("the limit is used up")
	}
	return &corepb.CheckLimitResponse{}, nil
}

func (c *factCore) ListReadyFiles(context.Context, *corepb.ListReadyFilesRequest, ...grpc.CallOption) (*corepb.ListReadyFilesResponse, error) {
	return &corepb.ListReadyFilesResponse{Files: c.ready}, nil
}

// pages gives any passage after its neighbour; the first letter of its ID says which file it is in.
type pages struct {
	spb.SearchServiceClient
	here string
}

func (p pages) GetContext(_ context.Context, in *spb.GetContextRequest, _ ...grpc.CallOption) (*spb.GetContextResponse, error) {
	file := p.here
	if in.Id[0] == 'b' {
		file = uuid.NewString()
	}
	return &spb.GetContextResponse{Passages: []*spb.Passage{{Id: uuid.NewString(), FileId: file, FileName: "lease.pdf", Page: 2}, {Id: in.Id, FileId: file, FileName: "lease.pdf", Page: 3}}}, nil
}

// judge says that the first fact it is asked about disagrees.
type judge struct {
	mpb.ModelGatewayServiceClient
	asked int
}

func (j *judge) Generate(context.Context, *mpb.GenerateRequest, ...grpc.CallOption) (mpb.ModelGatewayService_GenerateClient, error) {
	j.asked++
	return &once{text: `{"disagree":[1]}`}, nil
}

type once struct {
	grpc.ClientStream
	text string
}

func (o *once) Recv() (*mpb.GenerateResponse, error) {
	if o.text == "" {
		return nil, io.EOF
	}
	text := o.text
	o.text = ""
	return &mpb.GenerateResponse{Event: &mpb.GenerateResponse_Delta{Delta: text}}, nil
}

func TestCaseFacts(t *testing.T) {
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
	firm, client, matter := uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','contract')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner'),($1,$2,$4,'viewer')", firm, matter, owner, viewer)
	here := uuid.NewString()
	pub, key, _ := ed25519.GenerateKey(nil)
	about, model := &factCore{ready: []*corepb.ReadyFile{{Id: here, Name: "lease.pdf"}}}, &judge{}
	srv := httptest.NewServer(New(Needs{DB: db, Decisions: decisions{}, Core: about, Files: pages{here: here}, Models: model, Jobs: &log{}, Key: pub}))
	t.Cleanup(srv.Close)
	call := func(who uuid.UUID, want int, method, path, body string) string {
		t.Helper()
		r, _ := http.NewRequest(method, srv.URL+"/v1"+path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		token, _ := authz.Issue(key, firm, who, time.Now())
		r.Header.Set(authz.Header, token)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		got, _ := io.ReadAll(res.Body)
		if res.StatusCode != want {
			t.Errorf("%s %s %s: %d %s, want %d", method, path, body, res.StatusCode, got, want)
		}
		return string(got)
	}
	all := "/matters/" + matter.String() + "/facts"
	add := func(want int, id uuid.UUID, more string) (a FactAnswer) {
		t.Helper()
		if got := call(owner, want, "POST", all, `{"id":"`+id.String()+`",`+more+`}`); want == 200 {
			if err := json.Unmarshal([]byte(got), &a); err != nil {
				t.Fatal(err)
			}
		}
		return a
	}

	// Who may do what.
	sent, passage, elsewhere := uuid.New(), "a"+uuid.NewString()[1:], "b"+uuid.NewString()[1:]
	call(stranger, 404, "GET", all, "")
	for _, who := range []uuid.UUID{stranger, viewer} {
		call(who, 404, "POST", all, `{"id":"`+sent.String()+`","text":"x"}`)
	}
	add(400, uuid.New(), `"text":"  "`)
	add(404, uuid.New(), `"text":"From another matter.","passageIds":["`+elsewhere+`"]`)
	for range 2 { // the same request twice
		if a := add(200, sent, `"text":" The notice was sent on 3 March 2025. ","passageIds":["`+passage+`"]`); !a.Saved || a.Unchecked || a.Against != nil {
			t.Errorf("%+v", a)
		}
	}
	if got := call(viewer, 200, "GET", all, ""); strings.Count(got, `"text"`) != 1 || !strings.Contains(got, `"title":"lease.pdf"`) || !strings.Contains(got, `"page":3`) || !strings.Contains(got, passage) || !strings.Contains(got, `"text":"The notice was sent on 3 March 2025."`) {
		t.Errorf("the facts: %s", got)
	}

	// A fact that disagrees is not saved until the lawyer says which is right.
	later := uuid.New()
	words := `"text":"The notice was sent on 5 March 2025."`
	if a := add(200, later, words); a.Saved || a.Against == nil || a.Against.Id != sent {
		t.Errorf("a clash: %+v", a)
	}
	if model.asked != 0 {
		t.Error("the model was asked what our code could tell")
	}
	add(400, later, words+`,"settled":[{"factId":"`+sent.String()+`","how":"maybe"}]`)
	if a := add(200, later, words+`,"settled":[{"factId":"`+sent.String()+`","how":"both"}]`); !a.Saved {
		t.Errorf("both right: %+v", a)
	}
	call(owner, 204, "DELETE", "/facts/"+later.String(), "")
	if a := add(200, later, words+`,"settled":[{"factId":"`+sent.String()+`","how":"replace"}]`); !a.Saved {
		t.Errorf("the new one is right: %+v", a)
	}
	if got := call(owner, 200, "GET", all, ""); strings.Contains(got, "3 March") || !strings.Contains(got, "5 March") {
		t.Errorf("after replacing: %s", got)
	}

	// What our code cannot tell, the model is asked; without it the fact is saved, and says so.
	if a := add(200, uuid.New(), `"text":"A courier carried the notice that was sent."`); a.Saved || a.Against == nil || model.asked != 1 {
		t.Errorf("the model's view: %+v", a)
	}
	about.spent = true
	if a := add(200, uuid.New(), `"text":"A courier carried the notice that was sent."`); !a.Saved || !a.Unchecked {
		t.Errorf("without the model: %+v", a)
	}
	about.spent = false

	// The agent's proposal counts once a lawyer saves it.
	theirs := uuid.New()
	sql("INSERT INTO agents.facts (id,firm_id,matter_id,text,state,task_id) VALUES ($1,$2,$3,'The agent suggests this.','proposed',$4)", theirs, firm, matter, uuid.New())
	one := "/facts/" + theirs.String()
	for _, who := range []uuid.UUID{stranger, viewer} {
		call(who, 404, "PUT", one, `{"text":"x"}`)
		call(who, 404, "DELETE", one, "")
	}
	door := &facts.Server{DB: db}
	list := func(who uuid.UUID, thread string) (out []string, err error) {
		token, _ := authz.Issue(key, firm, who, time.Now())
		in := metadata.NewIncomingContext(ctx, metadata.Pairs(authz.Header, token))
		_, err = authz.RequireGRPC(pub)(in, &apb.ListFactsRequest{MatterId: matter.String(), ThreadId: thread}, &grpc.UnaryServerInfo{}, func(ctx context.Context, req any) (any, error) {
			r, err := door.ListFacts(ctx, req.(*apb.ListFactsRequest))
			for _, f := range r.GetFacts() {
				out = append(out, f.Text)
			}
			return r, err
		})
		return out, err
	}
	before, err := list(viewer, "")
	if err != nil || strings.Contains(strings.Join(before, " "), "suggests") {
		t.Errorf("research was given %v, %v", before, err)
	}
	if _, err := list(stranger, ""); err == nil {
		t.Error("a stranger was given the facts")
	}
	call(owner, 200, "PUT", one, `{"text":"Better words."}`)

	// Leaving one out counts for one person in one thread.
	thread, other := uuid.NewString(), uuid.NewString()
	call(stranger, 404, "PUT", one+"/threads/"+thread, "")
	call(viewer, 204, "PUT", one+"/threads/"+thread, "")
	call(viewer, 204, "PUT", one+"/threads/"+thread, "")
	for _, c := range []struct {
		who    uuid.UUID
		thread string
		used   bool
	}{{viewer, thread, false}, {viewer, other, true}, {owner, thread, true}} {
		got, err := list(c.who, c.thread)
		if used := strings.Contains(strings.Join(got, " "), "Better words."); used != c.used || err != nil {
			t.Errorf("%+v: %v %v", c, got, err)
		}
	}
	if got := call(viewer, 200, "GET", all+"?threadId="+thread, ""); strings.Count(got, `"leftOut":true`) != 1 {
		t.Errorf("the ticks: %s", got)
	}
	call(viewer, 204, "DELETE", one+"/threads/"+thread, "")
	if got, _ := list(viewer, thread); !strings.Contains(strings.Join(got, " "), "Better words.") {
		t.Errorf("used again: %v", got)
	}

	sql("INSERT INTO agents.facts (id,firm_id,matter_id,text,state,saved_by) SELECT gen_random_uuid(),$1,$2,'n'||g,'saved',$3 FROM generate_series(1,47) g", firm, matter, owner)
	add(400, uuid.New(), `"text":"One too many."`)
	call(owner, 200, "PUT", one, `{"text":"Changing one needs no new place."}`)
	call(viewer, 204, "PUT", one+"/threads/"+thread, "")
	call(owner, 204, "DELETE", one, "")
	call(owner, 404, "DELETE", one, "")
	var left int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM agents.facts_left_out").Scan(&left); err != nil || left != 0 {
		t.Errorf("%d choices are left of a deleted fact, %v", left, err)
	}
}
