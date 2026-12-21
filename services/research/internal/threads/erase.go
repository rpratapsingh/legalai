package threads

import (
	"context"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/researchv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/erase"
	"legalai.local/legalai/libs/go/tenantdb"
)

// Eraser removes a deleted matter's threads, or one deleted file's quotes. What it
// may remove is decided by the database, so it needs no identity.
type Eraser struct {
	pb.UnimplementedThreadEraseServiceServer
	DB    *tenantdb.DB
	Files spb.SearchEraseServiceClient
}

func (e *Eraser) EraseThreads(ctx context.Context, in *pb.EraseThreadsRequest) (*pb.EraseThreadsResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a deletion ID")
	}
	passages, err := erase.Passages(ctx, e.Files, in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "try again")
	}
	out := &pb.EraseThreadsResponse{}
	if err := e.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT research.erase($1,$2,$3)`, id, passages, in.CountOnly).Scan(&out.Found)
	}); err != nil {
		slog.ErrorContext(ctx, "erasing threads failed")
		return nil, status.Error(codes.Unavailable, "try again")
	}
	return out, nil
}
