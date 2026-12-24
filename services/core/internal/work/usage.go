package work

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/services/core/internal/usage"
)

// Usage takes the model gateway's reports. They hold numbers and IDs only.
type Usage struct {
	pb.UnimplementedUsageServiceServer
	DB *firmdb.DB
}

func (s *Usage) RecordUsage(ctx context.Context, in *pb.RecordUsageRequest) (*pb.RecordUsageResponse, error) {
	report, err := uuid.Parse(in.ReportId)
	if err != nil || len(in.Used) == 0 || len(in.Used) > 1000 {
		return nil, status.Error(codes.InvalidArgument, "send a report ID and 1 to 1000 entries")
	}
	rows := make([]map[string]any, len(in.Used))
	for i, u := range in.Used {
		firm, e1 := uuid.Parse(u.FirmId)
		person, e2 := uuid.Parse(u.PersonId)
		matter, e3 := uuid.Parse(u.MatterId)
		if e1 != nil || e2 != nil || e3 != nil || u.Job == "" || u.Calls < 1 || u.InputTokens < 0 || u.OutputTokens < 0 || u.CachedTokens < 0 {
			return nil, status.Error(codes.InvalidArgument, "an entry is not complete")
		}
		rows[i] = map[string]any{"at": u.At, "firm": firm, "person": person, "matter": matter, "job": u.Job, "model": u.Model, "calls": u.Calls, "input": u.InputTokens, "output": u.OutputTokens, "cached": u.CachedTokens}
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "an entry is not valid")
	}
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return usage.Record(ctx, tx, report, raw)
	}); err != nil {
		slog.ErrorContext(ctx, "a usage report was not saved")
		return nil, status.Error(codes.Unavailable, "try again")
	}
	return &pb.RecordUsageResponse{}, nil
}
