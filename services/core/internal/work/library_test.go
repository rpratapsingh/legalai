package work

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

// Other services are given approved wording in use, and never a suggestion, a
// retired item or another firm's.
func TestOnlyApprovedWordingLeavesTheLibrary(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.NewWith(t, "app_core", testdb.Set{Schema: "core", Files: migrations.FS})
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
	firm, other, asha, bilal, nina := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", firm, other)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@f.test'),($2,$3,'b@f.test'),($4,$5,'n@g.test')", asha, bilal, firm, nina, other)
	item := func(title, state string, retired bool) uuid.UUID {
		id, live, next := uuid.New(), uuid.New(), uuid.New()
		sql("INSERT INTO core.library_items (id,firm_id,kind,owner_id) VALUES ($1,$2,'template',$3)", id, firm, asha)
		if state == "approved" {
			sql(`INSERT INTO core.library_versions (id,firm_id,item_id,number,title,body,state,made_by,decided_by,review_by) VALUES ($1,$2,$3,1,$4,'{"sections":[{"heading":"H","text":"Old words"}]}','approved',$5,$6,'2099-01-01')`, live, firm, id, title, asha, bilal)
			sql("UPDATE core.library_items SET live_version=$2 WHERE id=$1", id, live)
		}
		sql(`INSERT INTO core.library_versions (id,firm_id,item_id,number,title,body,made_by) VALUES ($1,$2,$3,2,$4,'{"sections":[{"heading":"H","text":"Only suggested"}]}',$5)`, next, firm, id, title+" new", asha)
		if retired {
			sql("UPDATE core.library_items SET retired_at=now() WHERE id=$1", id)
		}
		return id
	}
	good, suggested, retired := item("Notice", "approved", false), item("Draft", "suggested", false), item("Old", "approved", true)
	skill := item("Short note", "approved", false)
	sql("UPDATE core.library_items SET kind='skill' WHERE id=$1", skill)
	pub, key, _ := ed25519.GenerateKey(nil)
	l := &Library{DB: db}
	as := func(firm, who uuid.UUID, method string, do func(context.Context) error) error {
		c := ctx
		if who != uuid.Nil {
			token, _ := authz.Issue(key, firm, who, time.Now())
			c = metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
		}
		_, err := Guard(pub)(c, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(c context.Context, _ any) (any, error) { return nil, do(c) })
		return err
	}
	read := func(firm, who, id uuid.UUID) (words string, err error) {
		err = as(firm, who, pb.LibraryService_ReadApproved_FullMethodName, func(c context.Context) error {
			r, err := l.ReadApproved(c, &pb.ReadApprovedRequest{Id: id.String()})
			if err == nil {
				words = r.Sections[0].Text
			}
			return err
		})
		return words, err
	}
	if words, err := read(firm, bilal, good); err != nil || words != "Old words" {
		t.Errorf("got %q, %v", words, err)
	}
	for name, c := range map[string]struct {
		firm, who, id uuid.UUID
		want          codes.Code
	}{
		"a suggestion, even by its author": {firm, asha, suggested, codes.NotFound}, "a retired item": {firm, asha, retired, codes.NotFound},
		"a skill, which a person runs": {firm, asha, skill, codes.NotFound},
		"another firm":                 {other, nina, good, codes.NotFound}, "nobody": {firm, uuid.Nil, good, codes.Unauthenticated},
	} {
		if _, err := read(c.firm, c.who, c.id); status.Code(err) != c.want {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := as(firm, asha, pb.LibraryService_ListApproved_FullMethodName, func(c context.Context) error {
		for kind, n := range map[string]int{"": 1, "template": 1, "clause": 0} {
			if r, err := l.ListApproved(c, &pb.ListApprovedRequest{Kind: kind}); err != nil || len(r.Items) != n {
				t.Errorf("kind %q: %v, %v", kind, r, err)
			}
		}
		return nil
	}); err != nil {
		t.Error(err)
	}
}
