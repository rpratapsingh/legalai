package threads

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/research/migrations"
)

// The agents service can do no more here than the person it acts for.
func TestTheThreadDoorKeepsTheSameRules(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_research", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "research", Files: migrations.FS})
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
	firm, client, mine, other, thread, question := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	owner, viewer, stranger := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$4,'o@example.test'),($2,$4,'v@example.test'),($3,$4,'s@example.test')", owner, viewer, stranger, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, owner)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','litigation'),($2,$3,$4,'Q','litigation')", mine, other, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$4,'owner'),($1,$3,$4,'owner'),($1,$2,$5,'viewer')", firm, mine, other, owner, viewer)
	pub, key, _ := ed25519.GenerateKey(nil)
	need, s := authz.RequireGRPC(pub), &Server{Threads: &Service{DB: db}}
	as := func(who uuid.UUID, do func(context.Context) (any, error)) (any, error) {
		token, err := authz.Issue(key, firm, who, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		in := metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
		return need(in, nil, nil, func(c context.Context, _ any) (any, error) { return do(c) })
	}
	open := func(who, matter uuid.UUID) codes.Code {
		_, err := as(who, func(c context.Context) (any, error) {
			return s.OpenThread(c, &pb.OpenThreadRequest{ThreadId: thread.String(), MatterId: matter.String(), Title: "Notice"})
		})
		return status.Code(err)
	}
	readIn := func(who, matter uuid.UUID) (*pb.ReadThreadResponse, codes.Code) {
		r, err := as(who, func(c context.Context) (any, error) {
			return s.ReadThread(c, &pb.ReadThreadRequest{ThreadId: thread.String(), MatterId: matter.String(), Limit: 4})
		})
		out, _ := r.(*pb.ReadThreadResponse)
		return out, status.Code(err)
	}
	read := func(who uuid.UUID) (*pb.ReadThreadResponse, codes.Code) { return readIn(who, mine) }
	for name, c := range map[string]struct{ who, matter uuid.UUID }{"viewer": {viewer, mine}, "stranger": {stranger, mine}} {
		if got := open(c.who, c.matter); got != codes.NotFound {
			t.Errorf("%s started a thread: %v", name, got)
		}
	}
	if a, b, c := open(owner, mine), open(owner, mine), open(owner, other); a != codes.OK || b != codes.OK || c != codes.NotFound {
		t.Errorf("start %v, again %v, from another matter %v", a, b, c)
	}
	sql("INSERT INTO research.questions (id,firm_id,matter_id,thread_id,asked_by,body,confirmed,status) VALUES ($1,$2,$3,$4,$5,'Is it valid?',false,'answered')", question, firm, mine, thread, owner)
	sql(`INSERT INTO research.paragraphs (question_id,ordinal,firm_id,matter_id,body,sources) VALUES ($1,2,$2,$3,'Second.','[{}]'),($1,1,$2,$3,'First.','[{}]')`, question, firm, mine)
	if r, got := read(owner); got != codes.OK || len(r.Exchanges) != 1 || r.Exchanges[0].Answer != "First.\nSecond." {
		t.Errorf("read %v %v", r, got)
	}
	// The owner is on both matters, and still nothing crosses from one to the other.
	if _, got := readIn(owner, other); got != codes.NotFound {
		t.Errorf("read as a thread of another matter: %v", got)
	}
	if _, got := read(stranger); got != codes.NotFound {
		t.Errorf("a stranger read the thread: %v", got)
	}
	// The task marks the thread, also one that a question began, so that no second matter is added to it.
	var marked bool
	sql("UPDATE research.threads SET has_task=false WHERE id=$1", thread)
	if got := open(owner, mine); got != codes.OK {
		t.Errorf("a task in a thread with questions: %v", got)
	}
	if err := admin.QueryRow(ctx, "SELECT has_task FROM research.threads WHERE id=$1", thread).Scan(&marked); err != nil || !marked {
		t.Errorf("the thread is not marked: %v", err)
	}
	// What a task writes is open to everyone on its own matter, so it stays out of a thread that reads two.
	sql("UPDATE research.threads SET second_matter_id=$2 WHERE id=$1", thread, other)
	if _, got := read(owner); got != codes.NotFound || open(owner, mine) != codes.NotFound {
		t.Errorf("a task got into a thread that reads two matters: %v", got)
	}
	if _, err := need(ctx, nil, nil, func(context.Context, any) (any, error) { t.Error("let in without an identity"); return nil, nil }); status.Code(err) != codes.Unauthenticated {
		t.Errorf("no identity: %v", err)
	}
}
