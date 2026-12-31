package modelcalls

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc/metadata"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
)

func TestEveryPassageOfAFileIsListedOnce(t *testing.T) {
	in := &pb.GenerateRequest{
		Sources: []*pb.Source{{Id: "S1", PassageId: "p1"}, {Id: "S2"}, {Id: "S3", PassageId: "p2"}},
		Turns:   []*pb.Turn{{Blocks: []*pb.Block{{Kind: &pb.Block_Result{Result: &pb.ToolResult{Sources: []*pb.Source{{Id: "S4", PassageId: "p3"}, {Id: "S5", PassageId: "p1"}}}}}}}},
	}
	got := Passages(in)
	if len(got) != 3 || got[0] != "p1" || got[1] != "p2" || got[2] != "p3" {
		t.Errorf("got %v", got)
	}
}

func TestNoRecordNoCall(t *testing.T) {
	pool, err := pgxpool.New(context.Background(), "postgres://nobody:x@127.0.0.1:1/none?connect_timeout=1")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	s := &Store{Write: pool}
	in := &pb.GenerateRequest{Rules: "r", Turns: []*pb.Turn{{Role: pb.Turn_ROLE_USER, Text: "q"}}}
	who := func(matter uuid.UUID) context.Context {
		return metadata.NewIncomingContext(context.Background(), metadata.Pairs("x-legalai-for", uuid.NewString()+"/"+uuid.NewString()+"/"+matter.String()))
	}
	if c, err := s.Start(who(uuid.New()), "generate", "j", "p", "m", nil, in, nil); err == nil || c != nil {
		t.Error("a call for a matter went ahead without its record")
	}
	if c, err := s.Start(who(uuid.Nil), "generate", "j", "p", "m", nil, in, nil); err != nil || c != nil {
		t.Errorf("work for nobody, such as indexing public law, needs no record: %v", err)
	}
	var nothing *Store
	if c, err := nothing.Start(who(uuid.New()), "generate", "j", "p", "m", nil, in, nil); err != nil || c != nil {
		t.Error("a gateway without a store must still answer in tests")
	}
	c := (*Call)(nil)
	c.Text("x")
	c.Try()
	if c.Finish("m", 1, 1, 0, 0, "ok") != nil {
		t.Error("finishing no record failed")
	}
}
