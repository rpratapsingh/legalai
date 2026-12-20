package store

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/osearch"
	"legalai.local/legalai/libs/go/tenantdb"
)

// Eraser removes a deleted file's or matter's passages. What it may remove is
// decided by the database, so it needs no identity.
type Eraser struct {
	pb.UnimplementedSearchEraseServiceServer
	DB     *tenantdb.DB
	Search *osearch.Client
	Index  string
}

func (s *Eraser) ListErasing(ctx context.Context, in *pb.ListErasingRequest) (*pb.ListErasingResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	var after *uuid.UUID
	if in.After != "" {
		a, bad := uuid.Parse(in.After)
		after, err = &a, errors.Join(err, bad)
	}
	if err != nil || in.Limit < 1 || in.Limit > 5000 {
		return nil, status.Error(codes.InvalidArgument, "send a deletion and a limit of 1 to 5000")
	}
	out := &pb.ListErasingResponse{}
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT p::text FROM search.list_erasing($1,$2,$3) p`, id, after, in.Limit)
		if err != nil {
			return err
		}
		out.PassageIds, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return nil, hide(ctx, "list what to erase", err)
	}
	return out, nil
}

// ErasePassages clears the index before the database. After a crash in between,
// the rows still say what is left to do.
func (s *Eraser) ErasePassages(ctx context.Context, in *pb.ErasePassagesRequest) (*pb.ErasePassagesResponse, error) {
	id, err := uuid.Parse(in.DeletionId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a deletion ID")
	}
	var firm, project uuid.UUID
	var document *uuid.UUID
	err = s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, project, document FROM search.erasing($1)`, id).Scan(&firm, &project, &document)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return &pb.ErasePassagesResponse{}, nil
	}
	if err != nil {
		return nil, hide(ctx, "what to erase", err)
	}
	only := []any{map[string]any{"term": map[string]any{"firm_id": firm}}, map[string]any{"term": map[string]any{"project_id": project}}}
	if document != nil {
		only = append(only, map[string]any{"term": map[string]any{"document_id": document}})
	}
	query := map[string]any{"query": map[string]any{"bool": map[string]any{"filter": only}}}
	if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_refresh", nil, nil); err != nil {
		return nil, hide(ctx, "refresh", err)
	}
	var found struct{ Count, Deleted int64 }
	if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_count", query, &found); err != nil {
		return nil, hide(ctx, "count", err)
	}
	for left := found.Count; !in.CountOnly && left > 0; { // in pieces that fit the time one call gets
		if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_delete_by_query?refresh=true&conflicts=proceed&max_docs=5000", query, &found); err != nil {
			return nil, hide(ctx, "erase", err)
		}
		if found.Deleted == 0 {
			break // the count that follows will show it
		}
		left -= found.Deleted
	}
	var rows int64
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT search.erase($1,$2)`, id, in.CountOnly).Scan(&rows)
	}); err != nil {
		return nil, hide(ctx, "erase rows", err)
	}
	return &pb.ErasePassagesResponse{Found: max(rows, found.Count)}, nil
}
