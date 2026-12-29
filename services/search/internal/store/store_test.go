package store

import (
	"context"
	"crypto/ed25519"
	"hash/fnv"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/testdb"
	coredb "legalai.local/legalai/services/core/migrations"
	"legalai.local/legalai/services/search/migrations"
)

type words struct{ mpb.ModelGatewayServiceClient }

func (words) Embed(_ context.Context, in *mpb.EmbedRequest, _ ...grpc.CallOption) (*mpb.EmbedResponse, error) {
	out := &mpb.EmbedResponse{}
	for _, t := range in.Texts {
		v := make([]float32, vectorSize)
		v[0] = 0.01
		for _, w := range strings.Fields(strings.ToLower(t)) {
			h := fnv.New32()
			h.Write([]byte(w))
			v[1+h.Sum32()%(vectorSize-1)]++
		}
		out.Vectors = append(out.Vectors, &mpb.Vector{Values: v})
	}
	return out, nil
}

func TestDocumentsStayInTheirMatter(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_search", testdb.Set{Schema: "core", Files: coredb.FS}, testdb.Set{Schema: "search", Files: migrations.FS})
	db, err := firmdb.Open(ctx, app, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { admin.Close(ctx) })
	sql := func(q string, a ...any) {
		t.Helper()
		if _, err := admin.Exec(ctx, q, a...); err != nil {
			t.Fatal(err)
		}
	}
	firm, asha, bilal, client, p1, p2 := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@example.test'),($2,$3,'b@example.test')", asha, bilal, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, asha)
	for _, p := range []uuid.UUID{p1, p2} {
		sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", p, firm, client)
		sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", firm, p, asha)
	}
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'viewer')", firm, p2, bilal)

	url := os.Getenv("TEST_OPENSEARCH_URL")
	if url == "" {
		url = "http://127.0.0.1:9200"
	}
	s := &Server{DB: db, Search: osearch.New(url), Models: words{}, Index: "test-" + uuid.NewString()}
	if err := s.EnsureIndex(ctx); err != nil {
		t.Fatalf("OpenSearch is not reachable; run `make up`: %v", err)
	}
	t.Cleanup(func() { _ = s.Search.Do(ctx, http.MethodDelete, "/"+s.Index, nil, nil) })
	pub, key, _ := ed25519.GenerateKey(nil)
	l := bufconn.Listen(1 << 20)
	g := grpc.NewServer(grpc.UnaryInterceptor(authz.RequireGRPC(pub)))
	pb.RegisterSearchServiceServer(g, s)
	go func() { _ = g.Serve(l) }()
	t.Cleanup(g.Stop)
	conn, err := grpc.NewClient("passthrough:///x", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithContextDialer(func(c context.Context, _ string) (net.Conn, error) { return l.DialContext(c) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	c := pb.NewSearchServiceClient(conn)
	as := func(u uuid.UUID) context.Context {
		token, _ := authz.Issue(key, firm, u, time.Now())
		scope, err := authz.Verify(pub, token)
		if err != nil {
			t.Fatal(err)
		}
		return authz.Pass(ctx, scope)
	}
	put := func(u, matter uuid.UUID, name, text string) error {
		_, err := c.PutPassages(as(u), &pb.PutPassagesRequest{MatterId: matter.String(), FileId: uuid.NewSHA1(matter, []byte(name)).String(), FileName: name,
			Passages: []*pb.NewPassage{{Ordinal: 0, Page: 1, Text: text}, {Ordinal: 1, Page: 2, Text: "A second page about something else entirely."}}})
		return err
	}
	find := func(u, matter uuid.UUID, q string) []*pb.Passage {
		t.Helper()
		r, err := c.SearchMatter(as(u), &pb.SearchMatterRequest{MatterId: matter.String(), Query: q, Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return r.Passages
	}
	for range 2 { // the second time changes nothing
		if err := put(asha, p1, "letter.pdf", "The secret settlement figure is ninety lakh rupees."); err != nil {
			t.Fatal(err)
		}
	}
	if err := put(asha, p2, "notice.pdf", "The notice was served under section 138 on the fourth of March."); err != nil {
		t.Fatal(err)
	}
	if err := put(asha, p2, "हिंदी.pdf", "अपीलकर्ता को सेवा से हटा दिया गया था और उसने अपील की।"); err != nil {
		t.Fatal(err)
	}
	if got := find(asha, p1, "settlement figure"); len(got) != 2 || got[0].FileName != "letter.pdf" || got[0].Page != 1 {
		t.Errorf("own matter: %v", got)
	}
	// The same person, asking in another of their matters, must not see it.
	for _, u := range []uuid.UUID{asha, bilal} {
		for _, p := range find(u, p2, "secret settlement figure ninety lakh") {
			if strings.Contains(p.Text, "ninety") {
				t.Error("a passage crossed from one matter to another")
			}
		}
	}
	if got := find(asha, p2, "u/s 138"); len(got) == 0 || !strings.Contains(got[0].Text, "fourth of March") {
		t.Errorf("section search: %v", got)
	}
	if got := find(asha, p2, "अपीलकर्ता सेवा"); len(got) == 0 || got[0].FileName != "हिंदी.pdf" {
		t.Errorf("hindi search: %v", got)
	}
	secret := find(asha, p1, "settlement")[0].Id
	if r, err := c.GetContext(as(asha), &pb.GetContextRequest{Id: secret}); err != nil || len(r.Passages) != 2 {
		t.Errorf("context: %v %v", r, err)
	}
	if r, err := c.GetContext(as(bilal), &pb.GetContextRequest{Id: secret}); err != nil || len(r.Passages) != 0 {
		t.Errorf("a stranger opened a passage by its id: %v %v", r, err)
	}
	if _, err := c.SearchMatter(as(bilal), &pb.SearchMatterRequest{MatterId: p1.String(), Query: "x", Limit: 5}); status.Code(err) != codes.NotFound {
		t.Errorf("a stranger searched a matter: %v", err)
	}
	if err := put(bilal, p2, "x.pdf", "viewers cannot add documents here"); status.Code(err) != codes.NotFound {
		t.Errorf("a viewer added a document: %v", err)
	}
	if _, err := c.SearchMatter(ctx, &pb.SearchMatterRequest{MatterId: p1.String(), Query: "x", Limit: 5}); status.Code(err) != codes.Unauthenticated {
		t.Errorf("a call without an identity: %v", err)
	}

	// A lawyer corrects a line: search finds the new words and not the old, under
	// the same passage, and leaving the correction out brings the old ones back.
	correction := func(u uuid.UUID, says ...*pb.Correction) (*pb.CorrectPageResponse, error) {
		return c.CorrectPage(as(u), &pb.CorrectPageRequest{MatterId: p2.String(), FileId: uuid.NewSHA1(p2, []byte("notice.pdf")).String(), Page: 1, Corrections: says})
	}
	march := &pb.Correction{ReadAs: "the fourth of  March", Corrected: "the fifth of March"}
	if _, err := correction(bilal, march); status.Code(err) != codes.NotFound {
		t.Errorf("a viewer corrected a page: %v", err)
	}
	for range 2 {
		if r, err := correction(asha, march, &pb.Correction{ReadAs: "not on this page", Corrected: "x"}); err != nil || !r.Applied[0] || r.Applied[1] {
			t.Errorf("correcting: %v %v", r, err)
		}
	}
	before := find(asha, p2, "fifth march")[0]
	if before.Text != "The notice was served under section 138 on the fifth of March." {
		t.Errorf("after a correction: %v", before)
	}
	if _, err := correction(asha); err != nil {
		t.Error(err)
	}
	if got := find(asha, p2, "fourth march")[0]; !strings.Contains(got.Text, "fourth of March") || got.Id != before.Id {
		t.Errorf("after taking it back: %v", got)
	}

	// A file in the trash is gone from every read at once, and comes back whole.
	letter, deletion := uuid.NewSHA1(p1, []byte("letter.pdf")), uuid.New()
	sql("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,file_id,matter,client,state,asked_by,erase_after) VALUES ($1,$2,$3,$4,$5,'P','C','trash',$6,now())", deletion, firm, p1, client, letter, asha)
	if got := find(asha, p1, "settlement figure"); len(got) != 0 {
		t.Errorf("a file in the trash was found: %v", got)
	}
	if r, err := c.GetContext(as(asha), &pb.GetContextRequest{Id: secret}); err != nil || len(r.Passages) != 0 {
		t.Errorf("a source in the trash opened: %v %v", r, err)
	}
	e := &Eraser{DB: db, Search: s.Search, Index: s.Index}
	erase := func(id uuid.UUID, count bool) int64 {
		t.Helper()
		r, err := e.ErasePassages(ctx, &pb.ErasePassagesRequest{DeletionId: id.String(), CountOnly: count})
		if err != nil {
			t.Fatal(err)
		}
		return r.Found
	}
	if n := erase(deletion, false); n != 0 {
		t.Errorf("%d passages were erased while still in the trash", n)
	}
	sql("UPDATE core.deletions SET state='restored' WHERE id=$1", deletion)
	if got := find(asha, p1, "settlement figure"); len(got) != 2 {
		t.Errorf("after restoring: %v", got)
	}

	// Erased: first the one file, then the whole other matter, from rows and index.
	sql("UPDATE core.deletions SET state='erasing' WHERE id=$1", deletion)
	if r, err := e.ListErasing(ctx, &pb.ListErasingRequest{DeletionId: deletion.String(), Limit: 1}); err != nil || len(r.PassageIds) != 1 {
		t.Errorf("listing: %v %v", r, err)
	}
	if a, b, c := erase(deletion, true), erase(deletion, false), erase(deletion, true); a != 2 || b != 2 || c != 0 {
		t.Errorf("counted %d, erased %d, left %d", a, b, c)
	}
	if got := find(asha, p2, "notice section 138"); len(got) == 0 {
		t.Error("the other matter lost its passages")
	}
	whole := uuid.New()
	sql("INSERT INTO core.deletions (id,firm_id,matter_id,client_id,matter,client,state,asked_by,decided_by,erase_after) VALUES ($1,$2,$3,$4,'P','C','erasing',$5,$6,now())", whole, firm, p2, client, asha, bilal)
	if a, b := erase(whole, false), erase(whole, true); a != 4 || b != 0 {
		t.Errorf("erased %d of the matter, left %d", a, b)
	}
	var count struct{ Count int }
	if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_count", nil, &count); err != nil || count.Count != 0 {
		t.Errorf("the index still holds %d passages, %v", count.Count, err)
	}
}
