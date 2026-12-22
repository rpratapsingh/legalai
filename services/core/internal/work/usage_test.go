package work

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/testdb"
	"legalai.local/legalai/services/core/migrations"
)

func TestUsageIsCountedOncePerFirm(t *testing.T) {
	ctx := context.Background()
	adminURL, appURL := testdb.New(t, "app_core", migrations.FS)
	db, err := tenantdb.Open(ctx, appURL, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	admin, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	firm, other, asha, eve, matter := uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	for _, q := range []struct {
		sql  string
		args []any
	}{{"INSERT INTO core.firms VALUES ($1,'F'),($2,'G')", []any{firm, other}},
		{"INSERT INTO core.people (id,firm_id,email) VALUES ($1,$3,'a@f.test'),($2,$4,'e@g.test')", []any{asha, eve, firm, other}}} {
		if _, err := admin.Exec(ctx, q.sql, q.args...); err != nil {
			t.Fatal(err)
		}
	}
	s := &Usage{DB: db}
	used := func(f, p uuid.UUID, at time.Time, tokens int64) *pb.Used {
		return &pb.Used{FirmId: f.String(), PersonId: p.String(), MatterId: matter.String(), Job: "drafting", Model: "m", At: at.Unix(), Calls: 1, InputTokens: tokens, OutputTokens: 1}
	}
	// 20:00 in London on 31 December is already January in India.
	turn := time.Date(2026, 12, 31, 20, 0, 0, 0, time.UTC)
	in := &pb.RecordUsageRequest{ReportId: uuid.NewString(), Used: []*pb.Used{used(firm, asha, turn, 10), used(firm, asha, turn, 5), used(other, eve, turn, 100), used(firm, eve, turn, 1000)}}
	for range 3 {
		if _, err := s.RecordUsage(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.RecordUsage(ctx, &pb.RecordUsageRequest{ReportId: uuid.NewString(), Used: []*pb.Used{used(firm, asha, turn, 10)}}); err != nil {
		t.Fatal(err)
	}
	for f, want := range map[uuid.UUID]int64{firm: 25, other: 100} { // a person of another firm is not counted here
		var input, calls int64
		var day time.Time
		if err := admin.QueryRow(ctx, "SELECT sum(input_tokens), sum(calls), min(day) FROM core.usage WHERE firm_id=$1", f).Scan(&input, &calls, &day); err != nil || input != want || day.Format(time.DateOnly) != "2027-01-01" {
			t.Errorf("counted %d in %d calls on %s, %v", input, calls, day.Format(time.DateOnly), err)
		}
	}
	bad := used(firm, asha, turn, -1)
	if _, err := s.RecordUsage(ctx, &pb.RecordUsageRequest{ReportId: uuid.NewString(), Used: []*pb.Used{bad}}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("a negative number: %v", err)
	}
}
