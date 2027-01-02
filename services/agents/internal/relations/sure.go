package relations

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/agentsv1"
	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/related"
	"legalai.local/legalai/libs/go/rpcerr"
)

// Sure gives the relations that other work may build on: exact ones and those a
// lawyer confirmed. One that still waits for a lawyer guides nothing. A file in the
// trash keeps its relations, so the caller leaves out those it cannot read.
func Sure(ctx context.Context, tx pgx.Tx, matter uuid.UUID) ([]related.Relation, error) {
	rows, err := tx.Query(ctx, `SELECT from_file::text, to_file::text, kind FROM agents.file_relations WHERE matter_id=$1 AND state IN ('exact','confirmed') ORDER BY created_at, id`, matter)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[related.Relation])
}

// Server is for the research service, as the person asking.
type Server struct {
	pb.UnimplementedRelationServiceServer
	DB      *firmdb.DB
	Matters corepb.MatterServiceClient
}

func (s *Server) ListRelations(ctx context.Context, in *pb.ListRelationsRequest) (*pb.ListRelationsResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter")
	}
	var all []related.Relation
	// On the main database: one dismissed a moment ago must guide nothing.
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id = $1`, matter).Scan(&one); err != nil {
			return err
		}
		all, err = Sure(ctx, tx, matter)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "relations", err)
	}
	out := &pb.ListRelationsResponse{}
	if len(all) == 0 {
		return out, nil
	}
	files, err := s.Matters.ListReadyFiles(authz.Pass(ctx, authz.From(ctx)), &corepb.ListReadyFilesRequest{MatterId: in.MatterId})
	if err != nil {
		return nil, rpcerr.Status(ctx, "relations", err)
	}
	ready := map[string]bool{}
	for _, f := range files.Files {
		ready[f.Id] = true
	}
	for _, r := range all {
		if ready[r.From] && ready[r.To] {
			out.Relations = append(out.Relations, &pb.Relation{FromFile: r.From, ToFile: r.To, Kind: r.Kind})
		}
	}
	return out, nil
}
