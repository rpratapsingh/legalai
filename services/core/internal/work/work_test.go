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
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

func TestWorkLastsOnlyAsLongAsAccess(t *testing.T) {
	ctx := context.Background()
	adminURL, app := testdb.New(t, "app_core", migrations.FS)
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
	firm, asha, bilal, client, matter := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	sql("INSERT INTO core.firms VALUES ($1,'F')", firm)
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@example.test'),($2,$3,'b@example.test')", asha, bilal, firm)
	sql("INSERT INTO core.clients (id,firm_id,name,created_by) VALUES ($1,$2,'C',$3)", client, firm, asha)
	sql("INSERT INTO core.matters (id,firm_id,client_id,name,kind) VALUES ($1,$2,$3,'P','litigation')", matter, firm, client)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'owner')", firm, matter, asha)
	pub, key, _ := ed25519.GenerateKey(nil)
	s := &Server{DB: db, Key: key}
	// as makes a call through the same guard the real server uses.
	as := func(person uuid.UUID, method string, call func(context.Context) error) error {
		c := ctx
		if person != uuid.Nil {
			token, _ := authz.Issue(key, firm, person, time.Now())
			c = metadata.NewIncomingContext(ctx, metadata.Pairs("x-legalai-scope", token))
		}
		_, err := Guard(pub)(c, nil, &grpc.UnaryServerInfo{FullMethod: method}, func(c context.Context, _ any) (any, error) { return nil, call(c) })
		return err
	}
	id := uuid.NewString()
	start := func(person uuid.UUID, id string) error {
		return as(person, pb.MatterService_StartWork_FullMethodName, func(c context.Context) error {
			_, err := s.StartWork(c, &pb.StartWorkRequest{WorkId: id, MatterId: matter.String()})
			return err
		})
	}
	want := func(what string, err error, code codes.Code) {
		t.Helper()
		if status.Code(err) != code {
			t.Errorf("%s: got %v, want %v", what, err, code)
		}
	}
	want("no identity", start(uuid.Nil, id), codes.Unauthenticated)
	want("a colleague without access", start(bilal, id), codes.NotFound)
	want("the owner", start(asha, id), codes.OK)
	want("the owner again", start(asha, id), codes.OK)
	sql("INSERT INTO core.matter_members VALUES ($1,$2,$3,'editor')", firm, matter, bilal)
	want("an editor taking over someone else's work", start(bilal, id), codes.NotFound)
	open := func(id string) error { _, err := s.OpenWork(ctx, &pb.OpenWorkRequest{WorkId: id}); return err }
	want("open", open(id), codes.OK)
	want("unknown work", open(uuid.NewString()), codes.NotFound)
	sql("UPDATE core.matter_members SET role='viewer' WHERE person_id=$1", asha)
	want("after becoming a viewer", open(id), codes.NotFound)
	sql("UPDATE core.matter_members SET role='owner' WHERE person_id=$1", asha)
	sql("UPDATE core.work SET expires_at=now()")
	want("after it expired", open(id), codes.NotFound)
	sql("UPDATE core.work SET expires_at=now()+interval '1 day'")
	for range 2 {
		_, err = s.EndWork(ctx, &pb.EndWorkRequest{WorkId: id})
		want("end", err, codes.OK)
	}
	want("after it ended", open(id), codes.NotFound)

	// A viewer may take a file out, and the activity log says so.
	carol := uuid.New()
	sql("INSERT INTO core.people (id,firm_id,email) VALUES ($1,$2,'c@example.test')", carol, firm)
	sql("UPDATE core.matter_members SET role='viewer' WHERE person_id=$1", bilal)
	export := func(person uuid.UUID, what, item, format string) error {
		return as(person, pb.MatterService_RecordExport_FullMethodName, func(c context.Context) error {
			_, err := s.RecordExport(c, &pb.RecordExportRequest{MatterId: matter.String(), What: what, ItemId: item, Format: format})
			return err
		})
	}
	want("an export without an identity", export(uuid.Nil, "table", id, "excel"), codes.Unauthenticated)
	want("an export by someone outside", export(carol, "table", id, "excel"), codes.NotFound)
	want("an unknown kind", export(bilal, "everything", "", "excel"), codes.InvalidArgument)
	want("an unknown format", export(bilal, "table", id, "pdf"), codes.InvalidArgument)
	want("an export by a viewer", export(bilal, "table", id, "excel"), codes.OK)
	var lines int
	if err := admin.QueryRow(ctx, "SELECT count(*) FROM core.activity WHERE action='file.exported' AND person_id=$1 AND detail->>'what'='table' AND detail->>'item'=$2", bilal, id).Scan(&lines); err != nil || lines != 1 {
		t.Errorf("the log has %d lines, %v", lines, err)
	}

	// Pages nobody could read are named, so "not found" can be qualified, and a file
	// tells when it was first ready.
	scan := uuid.New()
	sql(`INSERT INTO core.files (id,firm_id,matter_id,name,bytes,status,pages,warnings,uploaded_by) VALUES ($1,$2,$3,'scan.pdf',1,'ready',9,'["page 2: hard to read, please check","page 3: could not be read","page 7: could not be read"]',$4)`, scan, firm, matter, asha)
	sql("INSERT INTO core.file_steps (firm_id,matter_id,file_id,step,at) VALUES ($1,$2,$3,'ready','2027-01-02T03:04:05Z')", firm, matter, scan)
	email := uuid.New()
	sql(`INSERT INTO core.files (id,firm_id,matter_id,name,bytes,status,uploaded_by) VALUES ($1,$2,$3,'letter.eml',1,'ready',$4)`, email, firm, matter, asha)
	sql("UPDATE core.files SET title='Invented notice', doc_date='2026-03-05', doc_type='correspondence', summary='It asks for the rent.', part_of=$2, created_at=now()-interval '1 hour' WHERE id=$1", scan, email)
	want("the files", as(asha, pb.MatterService_ListReadyFiles_FullMethodName, func(c context.Context) error {
		r, err := s.ListReadyFiles(c, &pb.ListReadyFilesRequest{MatterId: matter.String()})
		if err == nil && fmt.Sprint(r.Files[0].UnreadPages) != "[3 7]" {
			t.Errorf("unread pages %v", r.Files[0].UnreadPages)
		}
		if err == nil {
			about := func(f *pb.ReadyFile) string {
				return strings.Join([]string{f.Title, f.Date, f.Type, f.Summary, f.PartOf}, "|")
			}
			if len(r.Files) != 2 || about(r.Files[0]) != "Invented notice|2026-03-05|correspondence|It asks for the rent.|"+email.String() || about(r.Files[1]) != "||||" {
				t.Errorf("what is known about the files: %v", r.Files)
			}
		}
		if err == nil && time.UnixMicro(r.Files[0].ReadyAt).UTC().Format(time.RFC3339) != "2027-01-02T03:04:05Z" {
			t.Errorf("ready at %d", r.Files[0].ReadyAt)
		}
		return err
	}), codes.OK)
}
