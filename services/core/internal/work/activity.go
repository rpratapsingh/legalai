package work

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/activity"
	"legalai.local/legalai/services/core/internal/usage"
)

// Activity is for research, as the person asking: the monthly limit, the log of
// what a person opened or asked, and the lines of scans that are not settled.
type Activity struct {
	pb.UnimplementedActivityServiceServer
	DB *firmdb.DB
}

func (a *Activity) CheckUsage(ctx context.Context, _ *pb.CheckUsageRequest) (*pb.CheckUsageResponse, error) {
	if err := a.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error { return usage.Check(ctx, tx) }); err != nil {
		return nil, rpcerr.Status(ctx, "activity", err)
	}
	return &pb.CheckUsageResponse{}, nil
}

// researched is what research may log; core logs the rest itself.
var researched = map[string]bool{"question.asked": true, "source.opened": true, "model_call.opened": true}

func (a *Activity) LogUse(ctx context.Context, in *pb.LogUseRequest) (*pb.LogUseResponse, error) {
	if !researched[in.Action] {
		return nil, status.Error(codes.InvalidArgument, "send what was opened or asked")
	}
	var matter *uuid.UUID
	if in.MatterId != "" || in.Action != "question.asked" { // only a question of law may have none
		id, err := uuid.Parse(in.MatterId)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "send a matter")
		}
		matter = &id
	}
	var item *uuid.UUID
	if in.ItemId != "" {
		id, err := uuid.Parse(in.ItemId)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "the item is not an ID")
		}
		item = &id
	}
	if err := a.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error { return activity.Use(ctx, tx, matter, in.Action, item) }); err != nil {
		return nil, rpcerr.Status(ctx, "activity", err)
	}
	return &pb.LogUseResponse{}, nil
}

func (a *Activity) ListUnsureReadings(ctx context.Context, in *pb.ListUnsureReadingsRequest) (*pb.ListUnsureReadingsResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter")
	}
	out := &pb.ListUnsureReadingsResponse{}
	// The row rules decide who may see them.
	if err := a.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.file_id::text, c.page, c.read_as, c.second FROM core.readings_to_check c JOIN core.files f ON f.firm_id = c.firm_id AND f.id = c.file_id
			WHERE c.matter_id = $1 AND c.decision = '' ORDER BY c.file_id, c.page, c.id LIMIT 5000`, matter)
		if err != nil {
			return err
		}
		out.Lines, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.UnsureLine, error) {
			u := &pb.UnsureLine{}
			return u, row.Scan(&u.FileId, &u.Page, &u.ReadAs, &u.Second)
		})
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "unsure readings", err)
	}
	return out, nil
}

// CheckFiles does not say which file is unknown.
func (a *Activity) CheckFiles(ctx context.Context, in *pb.CheckFilesRequest) (*pb.CheckFilesResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil || len(in.FileIds) == 0 || len(in.FileIds) > 1000 {
		return nil, status.Error(codes.InvalidArgument, "send a matter and up to 1000 files")
	}
	files := make([]uuid.UUID, len(in.FileIds))
	for i, id := range in.FileIds {
		if files[i], err = uuid.Parse(id); err != nil {
			return nil, status.Error(codes.InvalidArgument, "send file IDs")
		}
	}
	// On the main database, because a file may have become ready a moment ago. The
	// row rules leave out a hidden matter and what is in the trash.
	if err := a.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var missing bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM unnest($2::uuid[]) w(id) WHERE NOT EXISTS (
			SELECT 1 FROM core.files f WHERE f.id = w.id AND f.matter_id = $1 AND f.status = 'ready'))`, matter, files).Scan(&missing); err != nil {
			return err
		}
		if missing {
			return pgx.ErrNoRows
		}
		return nil
	}); err != nil {
		return nil, rpcerr.Status(ctx, "files", err)
	}
	return &pb.CheckFilesResponse{}, nil
}

// Decisions is for agents, as the lawyer deciding about the AI's work.
type Decisions struct {
	pb.UnimplementedDecisionServiceServer
	DB *firmdb.DB
}

func (d *Decisions) LogDecision(ctx context.Context, in *pb.LogDecisionRequest) (*pb.LogDecisionResponse, error) {
	matter, e1 := uuid.Parse(in.MatterId)
	item, e2 := uuid.Parse(in.ItemId)
	if e1 != nil || e2 != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter and an item")
	}
	var of *uuid.UUID
	if in.InId != "" {
		id, err := uuid.Parse(in.InId)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "what it is in is not an ID")
		}
		of = &id
	}
	if err := d.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error { return activity.Decision(ctx, tx, matter, in.On, item, in.How, of) }); err != nil {
		return nil, rpcerr.Status(ctx, "activity", err)
	}
	return &pb.LogDecisionResponse{}, nil
}
