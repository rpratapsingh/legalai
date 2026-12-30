package work

import (
	"context"
	"legalai.local/legalai/libs/go/rpcerr"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
)

// Library gives other services the firm's approved wording, and nothing else. A skill is
// not wording: package skills hands it over.
type Library struct {
	pb.UnimplementedLibraryServiceServer
	DB *firmdb.DB
}

const inUse = ` FROM core.library_items i JOIN core.library_versions v ON v.item_id=i.id AND v.id=i.live_version WHERE i.retired_at IS NULL AND v.state='approved' `

func (l *Library) ListApproved(ctx context.Context, in *pb.ListApprovedRequest) (*pb.ListApprovedResponse, error) {
	out := &pb.ListApprovedResponse{}
	if err := l.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT i.id::text, v.id::text, i.kind, v.title, v.about, v.number`+inUse+`AND i.kind<>'skill' AND ($1='' OR i.kind=$1) ORDER BY lower(v.title), i.id LIMIT 1000`, in.Kind)
		if err != nil {
			return err
		}
		out.Items, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.LibraryItem, error) {
			x := &pb.LibraryItem{}
			return x, row.Scan(&x.Id, &x.VersionId, &x.Kind, &x.Title, &x.About, &x.Number)
		})
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

func (l *Library) ReadApproved(ctx context.Context, in *pb.ReadApprovedRequest) (*pb.ReadApprovedResponse, error) {
	id, err := uuid.Parse(in.Id)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send the ID of an item")
	}
	var body struct {
		Sections []*pb.LibrarySection `json:"sections"`
		Text     string               `json:"text"`
		Rules    []*pb.LibraryRule    `json:"rules"`
	}
	x := &pb.LibraryItem{}
	if err := l.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT i.id::text, v.id::text, i.kind, v.title, v.about, v.number, v.body`+inUse+`AND i.kind<>'skill' AND i.id=$1`, id).Scan(&x.Id, &x.VersionId, &x.Kind, &x.Title, &x.About, &x.Number, &body)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return &pb.ReadApprovedResponse{Item: x, Sections: body.Sections, Text: body.Text, Rules: body.Rules}, nil
}
