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
	"legalai.local/legalai/libs/go/firmdb"
)

// Eraser removes a deleted matter's threads, or one deleted file's quotes. What it
// may remove is decided by the database, so it needs no identity.
type Eraser struct {
	pb.UnimplementedThreadEraseServiceServer
	DB    *firmdb.DB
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
	n, err := Erase(ctx, e.DB, id, passages, in.CountOnly)
	out.Found = n
	if err != nil {
		slog.ErrorContext(ctx, "erasing threads failed")
		return nil, status.Error(codes.Unavailable, "try again")
	}
	return out, nil
}

// Erase erases, or counts, research's part of a deletion that is being erased: a
// matter's threads, or an erased file's words inside saved answers. It runs as
// research_erase, which may touch only a matter being erased. research.scrub
// blanks an erased file's words inside saved answers.
func Erase(ctx context.Context, db firmdb.Beginner, deletion uuid.UUID, passages []string, countOnly bool) (n int64, err error) {
	_, err = firmdb.Erase(ctx, db, "research_erase", deletion, func(tx pgx.Tx, what firmdb.Erased) error {
		if what.File == nil {
			if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM research.threads WHERE firm_id = $1 AND matter_id = $2)
				+ (SELECT count(*) FROM research.questions WHERE firm_id = $1 AND matter_id = $2)
				+ (SELECT count(*) FROM research.paragraphs WHERE firm_id = $1 AND matter_id = $2)`, what.Firm, what.Matter).Scan(&n); err != nil || countOnly {
				return err
			}
			_, err := tx.Exec(ctx, `DELETE FROM research.threads WHERE firm_id = $1 AND matter_id = $2`, what.Firm, what.Matter)
			return err
		}
		file := what.File.String()
		if err := tx.QueryRow(ctx, `SELECT (SELECT count(*) FROM research.paragraphs WHERE firm_id = $1 AND matter_id = $2 AND sources <> research.scrub(sources, $3, $4))
			+ (SELECT count(*) FROM research.questions WHERE firm_id = $1 AND matter_id = $2 AND sources_read <> research.scrub(sources_read, $3, $4))`,
			what.Firm, what.Matter, file, passages).Scan(&n); err != nil || countOnly {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE research.questions SET sources_read = research.scrub(sources_read, $3, $4) WHERE firm_id = $1 AND matter_id = $2 AND sources_read <> research.scrub(sources_read, $3, $4)`,
			what.Firm, what.Matter, file, passages); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE research.paragraphs SET sources = research.scrub(sources, $3, $4) WHERE firm_id = $1 AND matter_id = $2 AND sources <> research.scrub(sources, $3, $4)`,
			what.Firm, what.Matter, file, passages)
		return err
	})
	return n, err
}
