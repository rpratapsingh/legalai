package relations

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	pb "legalai.local/legalai/contracts/gen/go/agentsv1"
	"legalai.local/legalai/libs/go/authz"
)

// Answers are led only by what is certain, between files the person can read now.
func TestOnlyCertainRelationsGuideAnAnswer(t *testing.T) {
	w := setup(t)
	ctx := context.Background()
	lease, amendment, letter, bill, gone := w.file("lease", "", ""), w.file("amendment", "", ""), w.file("letter", "", ""), w.file("bill", "", ""), uuid.NewString() // gone is in the trash
	w.sql(`INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,in_file,passage_id,page,quote) SELECT $1,gen_random_uuid(),$2,f::uuid,$3,'changes',s,'run',$3,gen_random_uuid(),1,'q' FROM unnest($4::text[],$5::text[]) x(f,s)`,
		w.firm, w.matter, lease, []string{amendment, letter, gone}, []string{"exact", "unclear", "exact"})
	w.sql(`INSERT INTO agents.file_relations (firm_id,id,matter_id,from_file,to_file,kind,state,found_by,decided_by) VALUES ($1,gen_random_uuid(),$2,$3,$4,'proves','confirmed','lawyer',$6),($1,gen_random_uuid(),$2,$5,$4,'proves','dismissed','lawyer',$6)`,
		w.firm, w.matter, bill, amendment, letter, w.asha)

	listen := bufconn.Listen(1 << 20)
	door := grpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(w.a.Base.Public)))
	pb.RegisterRelationServiceServer(door, &Server{DB: w.a.Base.DB, Matters: w.a.Matters})
	go func() { _ = door.Serve(listen) }()
	t.Cleanup(door.Stop)
	link, err := grpc.NewClient("passthrough:///door", grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listen.Dial() }), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { link.Close() })
	c := pb.NewRelationServiceClient(link)
	as := func(firm, person uuid.UUID) context.Context {
		token, err := authz.Issue(w.key, firm, person, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		who, err := authz.Verify(w.a.Base.Public, token)
		if err != nil {
			t.Fatal(err)
		}
		return authz.Pass(ctx, who)
	}
	r, err := c.ListRelations(as(w.firm, w.asha), &pb.ListRelationsRequest{MatterId: w.matter.String()})
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{lease: "lease", amendment: "amendment", letter: "letter", bill: "bill", gone: "gone"}
	got := map[string]bool{}
	for _, x := range r.Relations {
		got[names[x.FromFile]+" "+x.Kind+" "+names[x.ToFile]] = true
	}
	if len(got) != 2 || !got["amendment changes lease"] || !got["bill proves amendment"] {
		t.Errorf("got %v", got)
	}
	// A colleague outside the matter, and another firm, are told the same: nothing is there.
	bilal := uuid.New()
	w.sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'bilal@example.test')", bilal, w.firm)
	for _, who := range []context.Context{as(w.firm, bilal), as(uuid.New(), w.asha)} {
		if _, err := c.ListRelations(who, &pb.ListRelationsRequest{MatterId: w.matter.String()}); status.Code(err) != codes.NotFound {
			t.Errorf("a hidden matter: %v", err)
		}
	}
	if _, err := c.ListRelations(as(w.firm, w.asha), &pb.ListRelationsRequest{MatterId: "x"}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("no matter: %v", err)
	}
	if _, err := c.ListRelations(ctx, &pb.ListRelationsRequest{MatterId: w.matter.String()}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("nobody asks: %v", err)
	}
}
