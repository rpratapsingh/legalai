package store

import (
	"context"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/osearch"
)

// Eraser removes a deleted file's or matter's passages. What it may remove is
// decided by the database, so it needs no identity.
type Eraser struct {
	pb.UnimplementedSearchEraseServiceServer
	DB     *firmdb.DB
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
	if _, err := s.DB.Erase(ctx, "search_erase", id, func(tx pgx.Tx, what firmdb.Erased) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM search.passages WHERE firm_id = $1 AND matter_id = $2 AND ($3::uuid IS NULL OR file_id = $3)
			AND ($4::uuid IS NULL OR id > $4) ORDER BY id LIMIT $5`, what.Firm, what.Matter, what.File, after, in.Limit)
		if err != nil {
			return err
		}
		out.PassageIds, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "list what to erase", err)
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
	var what firmdb.Erased
	found, err := s.DB.Erase(ctx, "search_erase", id, func(_ pgx.Tx, e firmdb.Erased) error { what = e; return nil })
	if err != nil {
		return nil, rpcerr.Status(ctx, "what to erase", err)
	}
	if !found {
		return &pb.ErasePassagesResponse{}, nil
	}
	firm, matter, file := what.Firm, what.Matter, what.File
	only := []any{map[string]any{"term": map[string]any{"firm_id": firm}}, map[string]any{"term": map[string]any{"matter_id": matter}}}
	if file != nil {
		only = append(only, map[string]any{"term": map[string]any{"file_id": file}})
	}
	query := map[string]any{"query": map[string]any{"bool": map[string]any{"filter": only}}}
	if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_refresh", nil, nil); err != nil {
		return nil, rpcerr.Status(ctx, "refresh", err)
	}
	var index struct{ Count, Deleted int64 }
	if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_count", query, &index); err != nil {
		return nil, rpcerr.Status(ctx, "count", err)
	}
	for left := index.Count; !in.CountOnly && left > 0; { // in pieces that fit the time one call gets
		if err := s.Search.Do(ctx, http.MethodPost, "/"+s.Index+"/_delete_by_query?refresh=true&conflicts=proceed&max_docs=5000", query, &index); err != nil {
			return nil, rpcerr.Status(ctx, "erase", err)
		}
		if index.Deleted == 0 {
			break // the count that follows will show it
		}
		left -= index.Deleted
	}
	var rows int64
	if _, err := s.DB.Erase(ctx, "search_erase", id, func(tx pgx.Tx, e firmdb.Erased) error {
		q := `DELETE FROM search.passages WHERE firm_id = $1 AND matter_id = $2 AND ($3::uuid IS NULL OR file_id = $3)`
		if in.CountOnly {
			return tx.QueryRow(ctx, `SELECT count(*) FROM search.passages WHERE firm_id = $1 AND matter_id = $2 AND ($3::uuid IS NULL OR file_id = $3)`, e.Firm, e.Matter, e.File).Scan(&rows)
		}
		done, err := tx.Exec(ctx, q, e.Firm, e.Matter, e.File)
		rows = done.RowsAffected()
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "erase rows", err)
	}
	return &pb.ErasePassagesResponse{Found: max(rows, index.Count)}, nil
}
