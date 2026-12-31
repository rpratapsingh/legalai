package migrations_test

import (
	"context"
	"crypto/ed25519"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/services/modelgw/internal/modelcalls"
	"legalai.local/legalai/services/modelgw/internal/routes"
)

func TestAnAdminReadsFiguresAndNobodyReadsWordsThere(t *testing.T) {
	w := setup(t)
	id := w.record(w.matter, "p1", "It stopped.")
	for who, want := range map[uuid.UUID]int{w.owner: 0, w.editor: 0, w.viewer: 0, w.boss: 1} {
		if got := w.as(w.firm, who, "SELECT count(*) FROM modelgw.admin_calls"); got != want {
			t.Errorf("%v sees %d", who, got)
		}
	}
	if w.as(w.other, w.stranger, "SELECT count(*) FROM modelgw.admin_calls") != 0 || w.as(w.other, w.boss, "SELECT count(*) FROM modelgw.admin_calls") != 0 {
		t.Error("another firm's figures are shown")
	}
	w.sql("UPDATE core.people SET active=false WHERE id=$1", w.boss)
	if w.as(w.firm, w.boss, "SELECT count(*) FROM modelgw.admin_calls") != 0 {
		t.Error("an admin who was switched off still reads")
	}
	// Every column of the view, by name: a new one has to be thought about here.
	var columns string
	if err := w.admin.QueryRow(context.Background(), "SELECT string_agg(attname, ' ' ORDER BY attnum) FROM pg_attribute WHERE attrelid='modelgw.admin_calls'::regclass AND attnum>0").Scan(&columns); err != nil {
		t.Fatal(err)
	}
	if columns != "work job provider model outcome attempts input_tokens output_tokens cached_tokens ms dollars" {
		t.Errorf("the view holds %q", columns)
	}
	var row string
	if err := w.admin.QueryRow(context.Background(), "SELECT row_to_json(c)::text FROM modelgw.model_calls c WHERE id=$1", id).Scan(&row); err != nil || !strings.Contains(row, "stopped") {
		t.Fatalf("the words should be in the record itself: %v", err)
	}
}

func TestTheGatewayAddsUpOnlyForAnAdmin(t *testing.T) {
	w := setup(t)
	first := w.record(w.matter, "p1", "One.")
	second, fell, private := w.record(w.matter, "p1", "Two."), w.record(w.matter, "p1", "Three."), w.record(w.matter, "p1", "Dear Sir.")
	work := "task:" + uuid.NewString()
	priced := `{"Model":"qwen3:1.7b","InputPrice":2,"CachedPrice":1,"CacheWritePrice":3,"OutputPrice":10}`
	w.sql("UPDATE modelgw.model_calls SET work=$2, settings=$3, cached_tokens=4, cache_write_tokens=2 WHERE id=$1", first, work, priced)
	w.sql("UPDATE modelgw.model_calls SET work=$2, outcome='failed', attempts=3, input_tokens=0, output_tokens=0, settings=$3 WHERE id=$1", second, work, priced)
	w.sql("UPDATE modelgw.model_calls SET work=$2, model='another', settings=$3 WHERE id=$1", fell, work, priced)
	w.sql("UPDATE modelgw.model_calls SET work=$2 WHERE id=$1", private, work+"/written")

	ctx := context.Background()
	db, err := firmdb.Open(ctx, w.app.Config().ConnString(), "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	pub, key, _ := ed25519.GenerateKey(nil)
	s := &modelcalls.Server{Store: &modelcalls.Store{Read: db}, Key: pub, Routes: &routes.Table{Profile: "fake", Routes: map[string]routes.Route{"b": {Provider: "fake", Model: "m"}, "a": {Provider: "none"}}}}
	as := func(person uuid.UUID) context.Context {
		token, _ := authz.Issue(key, w.firm, person, time.Now())
		return metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
	}
	for _, person := range []uuid.UUID{w.owner, w.viewer, w.stranger} {
		if _, err := s.SumWork(as(person), &pb.SumWorkRequest{Works: []string{work}}); status.Code(err) != codes.NotFound {
			t.Errorf("figures for someone who is no admin: %v", err)
		}
		if _, err := s.ListRoutes(as(person), &pb.ListRoutesRequest{}); status.Code(err) != codes.NotFound {
			t.Errorf("routes for someone who is no admin: %v", err)
		}
	}
	if _, err := s.SumWork(ctx, &pb.SumWorkRequest{Works: []string{work}}); status.Code(err) == codes.OK {
		t.Error("figures for nobody")
	}
	if _, err := s.SumWork(as(w.boss), &pb.SumWorkRequest{Works: make([]string, 101)}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("too many at once: %v", err)
	}
	got, err := s.SumWork(as(w.boss), &pb.SumWorkRequest{Works: []string{work}})
	if err != nil || len(got.Stages) != 2 {
		t.Fatalf("got %v, %v", got, err)
	}
	// Three calls of the first model: 10 read and 5 written by two, 4 of one from the cache and 2 put into it:
	// 4 at 2, 4 at 1, 2 at 3 and 5 at 10 is 68 millionths. The failed one said nothing.
	if g := got.Stages[0]; g.Calls != 3 || g.Failed != 1 || g.Repeats != 2 || g.InputTokens != 20 || g.OutputTokens != 10 || g.CachedTokens != 4 || g.Unpriced != 2 || g.Dollars < 0.0000679 || g.Dollars > 0.0000681 {
		t.Errorf("the first model: %+v", g)
	}
	if g := got.Stages[1]; g.Model != "another" || g.Unpriced != 1 || g.Dollars != 0 {
		t.Errorf("the fallback model must have no price: %+v", g)
	}
	r, err := s.ListRoutes(as(w.boss), &pb.ListRoutesRequest{})
	if err != nil || r.Profile != "fake" || len(r.Routes) != 2 || r.Routes[0].Job != "a" || r.Routes[1].Model != "m" {
		t.Errorf("routes: %v, %v", r, err)
	}
}
