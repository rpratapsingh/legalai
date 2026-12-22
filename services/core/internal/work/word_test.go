package work

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

// maker stands in for ingest and refuses the edits it is told to.
type maker struct {
	ipb.WordServiceClient
	lines  []string
	asked  []*ipb.MakeEditedCopyRequest
	refuse []*ipb.WordRefusal
}

func (m *maker) ReadParagraphs(context.Context, *ipb.ReadParagraphsRequest, ...grpc.CallOption) (*ipb.ReadParagraphsResponse, error) {
	out := &ipb.ReadParagraphsResponse{Outcome: ipb.WordOutcome_WORD_OUTCOME_DONE}
	for i, l := range m.lines {
		out.Paragraphs = append(out.Paragraphs, &ipb.WordParagraph{Number: int32(i + 1), Text: l, Place: ipb.WordPlace_WORD_PLACE_BODY})
	}
	return out, nil
}

func (m *maker) MakeEditedCopy(_ context.Context, in *ipb.MakeEditedCopyRequest, _ ...grpc.CallOption) (*ipb.MakeEditedCopyResponse, error) {
	m.asked = append(m.asked, in)
	if len(m.refuse) == len(in.Edits) {
		return &ipb.MakeEditedCopyResponse{Outcome: ipb.WordOutcome_WORD_OUTCOME_NOTHING_TO_DO, Refused: m.refuse}, nil
	}
	return &ipb.MakeEditedCopyResponse{Outcome: ipb.WordOutcome_WORD_OUTCOME_DONE, Bytes: 321, Refused: m.refuse}, nil
}

type reader struct{ read []uuid.UUID }

func (r *reader) ReadDocument(_ context.Context, d uuid.UUID) error {
	r.read = append(r.read, d)
	return nil
}

func TestCopyWithChanges(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.New(t, "app_core", migrations.FS)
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
	number := func(q string, a ...any) (n int) {
		t.Helper()
		if err := admin.QueryRow(ctx, q, a...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	firm, asha, vera, bilal, client, matter, other := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	word, pdf, elsewhere := uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email,name) VALUES ($1,$4,'a@example.test','Asha Example'),($2,$4,'v@example.test',''),($3,$4,'b@example.test','')", asha, vera, bilal, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, asha)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$3,$4,'P','contract'),($2,$3,$4,'Q','contract')", matter, other, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$4,'owner'),($1,$3,$4,'owner'),($1,$2,$5,'viewer')", firm, matter, other, asha, vera)
	sql("INSERT INTO core.documents (id,firm_id,matter_id,name,bytes,status,uploaded_by) VALUES ($1,$4,$5,'supply.docx',9,'ready',$7),($2,$4,$5,'scan.pdf',9,'ready',$7),($3,$4,$6,'x.docx',9,'ready',$7)", word, pdf, elsewhere, firm, matter, other, asha)
	pub, key, _ := ed25519.GenerateKey(nil)
	m, r := &maker{lines: []string{"Supply agreement", "1. Liability  is capped.", "2. Notice is ten days.", "Signed"}}, &reader{}
	s := &Server{DB: db, Key: key, Word: m, Reader: r}
	make := func(person, from, fresh uuid.UUID, changes ...*pb.WordChange) (out *pb.CopyWithChangesResponse, err error) {
		c := ctx
		if person != uuid.Nil {
			token, _ := authz.Issue(key, firm, person, time.Now())
			c = metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
		}
		_, err = Guard(pub)(c, nil, &grpc.UnaryServerInfo{FullMethod: pb.MatterService_CopyWithChanges_FullMethodName}, func(c context.Context, _ any) (any, error) {
			var err error
			out, err = s.CopyWithChanges(c, &pb.CopyWithChangesRequest{MatterId: matter.String(), DocumentId: from.String(), NewDocumentId: fresh.String(), Changes: changes})
			return nil, err
		})
		return out, err
	}
	cap, lost := &pb.WordChange{Old: "Liability is capped.", New: "Liability is not capped.", Comment: "Why"}, &pb.WordChange{Old: "Nowhere", New: "x"}
	law, sure := &pb.WordChange{New: "One arbitrator."}, &pb.WordChange{New: "The goods are insured."}
	fresh := uuid.New()
	for what, c := range map[string]struct {
		who, from, fresh uuid.UUID
		want             codes.Code
	}{
		"nobody": {uuid.Nil, word, fresh, codes.Unauthenticated}, "a viewer": {vera, word, fresh, codes.NotFound}, "a stranger": {bilal, word, fresh, codes.NotFound},
		"a file of another matter": {asha, elsewhere, fresh, codes.NotFound}, "the file itself": {asha, word, word, codes.InvalidArgument}, "no ID": {asha, word, uuid.Nil, codes.InvalidArgument},
	} {
		if _, err := make(c.who, c.from, c.fresh, cap); status.Code(err) != c.want {
			t.Errorf("%s: %v", what, err)
		}
	}
	if got, err := make(asha, pdf, fresh, cap); err != nil || got.Outcome != "not_word" {
		t.Errorf("a PDF: %v %v", got, err)
	}
	if got, err := make(asha, word, fresh, lost); err != nil || got.Outcome != "nothing" || len(got.Refused) != 1 || got.Refused[0].Reason != "not_found" {
		t.Errorf("words that are not there: %v %v", got, err)
	}
	if len(m.asked) != 0 || len(r.read) != 0 || number("SELECT count(*) FROM core.documents") != 3 {
		t.Fatal("a copy was made for nothing")
	}

	find := func(person, from uuid.UUID) (out *pb.FindChangesResponse, err error) {
		token, _ := authz.Issue(key, firm, person, time.Now())
		c := metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
		_, err = Guard(pub)(c, nil, &grpc.UnaryServerInfo{FullMethod: pb.MatterService_FindChanges_FullMethodName}, func(c context.Context, _ any) (any, error) {
			var err error
			out, err = s.FindChanges(c, &pb.FindChangesRequest{MatterId: matter.String(), DocumentId: from.String(), Changes: []*pb.WordChange{cap, lost, law}})
			return nil, err
		})
		return out, err
	}
	if at, err := find(vera, word); err != nil || at.Outcome != "found" || len(at.Places) != 3 || at.Places[0].Paragraph != "1. Liability  is capped." || at.Places[0].Old != "Liability  is capped." || at.Places[1].Reason != "not_found" || at.Places[2].Paragraph != "2. Notice is ten days." {
		t.Errorf("where the changes belong: %v %v", at, err)
	}
	for _, c := range [][2]uuid.UUID{{bilal, word}, {asha, elsewhere}} {
		if _, err := find(c[0], c[1]); status.Code(err) != codes.NotFound {
			t.Errorf("a file that is hidden: %v", err)
		}
	}
	got, err := make(asha, word, fresh, lost, law, cap, sure)
	if err != nil || got.Outcome != "made" || !strings.HasPrefix(got.Name, "supply (edits ") || !strings.HasSuffix(got.Name, ").docx") || got.AddedAfter != "2. Notice is ten days." || len(got.Refused) != 1 || got.Refused[0].Change != 0 {
		t.Fatalf("the copy: %v %v", got, err)
	}
	ask := m.asked[0]
	if len(ask.Edits) != 2 || ask.Author != "Asha Example" || ask.Edits[0].Paragraph != 2 || ask.Edits[0].Old != "Liability  is capped." || ask.Edits[1].Paragraph != 3 || ask.Edits[1].Old != "" || ask.Edits[1].New != "One arbitrator.\nThe goods are insured." {
		t.Errorf("what ingest was asked: %v", ask)
	}
	if n := number("SELECT count(*) FROM core.documents WHERE id=$1 AND status='uploading' AND bytes=321 AND uploaded_by=$2", fresh, asha); n != 1 || fmt.Sprint(r.read) != fmt.Sprint([]uuid.UUID{fresh}) {
		t.Errorf("the copy must be read, and so scanned, before anyone opens it: %d, %v", n, r.read)
	}
	if again, err := make(asha, word, fresh, cap); err != nil || again.Name != got.Name || len(m.asked) != 1 {
		t.Errorf("the same ID makes the same copy: %v %v", again, err)
	}
	if n := number("SELECT count(*) FROM core.audit_events WHERE action='document.edited' AND person_id=$1", asha); n != 1 {
		t.Errorf("%d lines in the log", n)
	}
	if n := number("SELECT count(*) FROM core.audit_events WHERE detail::text ILIKE '%liability%'"); n != 0 {
		t.Error("the log holds words of the contract")
	}

	// What ingest refuses is told for every change it stood for.
	m.refuse = []*ipb.WordRefusal{{Edit: 1, Reason: ipb.WordReason_WORD_REASON_NO_ROOM}}
	if got, err = make(asha, word, uuid.New(), cap, law, sure); err != nil || got.Outcome != "made" || got.AddedAfter != "" || len(got.Refused) != 2 || got.Refused[1].Change != 2 || got.Refused[1].Reason != "not_possible" {
		t.Errorf("a refused insertion: %v %v", got, err)
	}
	m.refuse = []*ipb.WordRefusal{{Edit: 0, Reason: ipb.WordReason_WORD_REASON_OVERLAPS}}
	if got, err = make(asha, word, uuid.New(), cap); err != nil || got.Outcome != "nothing" || got.Refused[0].Reason != "overlaps" {
		t.Errorf("nothing left: %v %v", got, err)
	}
	m.refuse = nil
	if _, err = make(asha, word, elsewhere, cap); status.Code(err) != codes.NotFound {
		t.Errorf("the ID of another file: %v", err)
	}
}
