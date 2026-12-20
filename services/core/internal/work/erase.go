package work

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/tenantdb"
)

// Eraser answers the job that erases what was approved. It takes no identity and
// gives none out: the database functions allow only what is due.
type Eraser struct {
	pb.UnimplementedDeletionServiceServer
	DB *tenantdb.DB
}

func (e *Eraser) do(ctx context.Context, what string, fn func(pgx.Tx) error) error {
	err := e.DB.BeforeSignIn(ctx, fn)
	var pg *pgconn.PgError
	if err == nil {
		return nil
	}
	if errors.As(err, &pg) && pg.Code == "P0002" {
		return status.Error(codes.NotFound, "no such deletion")
	}
	code := ""
	if pg != nil {
		code = pg.Code
	}
	slog.ErrorContext(ctx, "erasing failed", "step", what, "pg_code", code)
	return status.Error(codes.Unavailable, "try again")
}

func (e *Eraser) ListDue(ctx context.Context, _ *pb.ListDueRequest) (*pb.ListDueResponse, error) {
	out := &pb.ListDueResponse{}
	return out, e.do(ctx, "list", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT d::text FROM core.due_deletions() d`)
		if err != nil {
			return err
		}
		out.DeletionIds, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
}

func (e *Eraser) StartErasing(ctx context.Context, in *pb.StartErasingRequest) (*pb.StartErasingResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a deletion ID")
	}
	out := &pb.StartErasingResponse{}
	return out, e.do(ctx, "start", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT firm::text, project::text, coalesce(document::text,'') FROM core.start_erasing($1)`, id).Scan(&out.FirmId, &out.ProjectId, &out.DocumentId)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out.Started = err == nil
		return err
	})
}

func (e *Eraser) SaveCounts(ctx context.Context, in *pb.SaveCountsRequest) (*pb.SaveCountsResponse, error) {
	return &pb.SaveCountsResponse{}, e.do(ctx, "count", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT core.count_erasing($1,jsonb_build_object('passages',$2::bigint,'stored',$3::bigint,'work',$4::bigint))`, in.DeletionId, in.Passages, in.Stored, in.Work)
		return err
	})
}

func (e *Eraser) FinishErasing(ctx context.Context, in *pb.FinishErasingRequest) (*pb.FinishErasingResponse, error) {
	return &pb.FinishErasingResponse{}, e.do(ctx, "finish", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT core.finish_erasing($1)`, in.DeletionId)
		return err
	})
}
