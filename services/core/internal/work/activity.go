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

// Activity is for research, as the person asking: the monthly limit, and the
// log of what a person opened or asked.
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
	matter, err := uuid.Parse(in.MatterId)
	if err != nil || !researched[in.Action] {
		return nil, status.Error(codes.InvalidArgument, "send a matter and what was opened or asked")
	}
	var item *uuid.UUID
	if in.ItemId != "" {
		id, err := uuid.Parse(in.ItemId)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "the item is not an ID")
		}
		item = &id
	}
	if err := a.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error { return activity.Use(ctx, tx, &matter, in.Action, item) }); err != nil {
		return nil, rpcerr.Status(ctx, "activity", err)
	}
	return &pb.LogUseResponse{}, nil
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
