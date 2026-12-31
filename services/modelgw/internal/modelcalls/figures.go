package modelcalls

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
)

const mostWorks = 100

// admin runs fn for an admin of the firm. Anyone else gets not found.
func (s *Server) admin(ctx context.Context, fn func(pgx.Tx) error) error {
	who, err := s.who(ctx)
	if err != nil {
		return err
	}
	allowed := false
	err = s.Store.Read.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&allowed); err != nil || !allowed {
			return err
		}
		return fn(tx)
	})
	if err != nil {
		return status.Error(codes.Unavailable, "try again")
	}
	if !allowed {
		return status.Error(codes.NotFound, "not found")
	}
	return nil
}

// SumWork adds up the calls of some pieces of work, by kind of work and model.
func (s *Server) SumWork(ctx context.Context, in *pb.SumWorkRequest) (*pb.SumWorkResponse, error) {
	if len(in.Works) > mostWorks {
		return nil, status.Error(codes.InvalidArgument, "too many at once")
	}
	out := &pb.SumWorkResponse{}
	err := s.admin(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT work, job, provider, model, count(*), count(*) FILTER (WHERE outcome IN ('failed', 'declined', 'cut_short')),
				sum(greatest(attempts - 1, 0))::bigint, sum(input_tokens)::bigint, sum(output_tokens)::bigint, sum(cached_tokens)::bigint, sum(ms)::bigint,
				coalesce(sum(dollars), 0)::float8, count(*) FILTER (WHERE dollars IS NULL)
			FROM modelgw.admin_calls WHERE work = ANY ($1) GROUP BY work, job, provider, model ORDER BY work, sum(input_tokens + output_tokens) DESC, job, model`, in.Works)
		if err != nil {
			return err
		}
		out.Stages, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.WorkStage, error) {
			g := &pb.WorkStage{}
			return g, row.Scan(&g.Work, &g.Job, &g.Provider, &g.Model, &g.Calls, &g.Failed, &g.Repeats, &g.InputTokens, &g.OutputTokens, &g.CachedTokens, &g.Ms, &g.Dollars, &g.Unpriced)
		})
		return err
	})
	return out, err
}

// ListRoutes says which model does each kind of work, as the settings have it.
func (s *Server) ListRoutes(ctx context.Context, _ *pb.ListRoutesRequest) (*pb.ListRoutesResponse, error) {
	if err := s.admin(ctx, func(pgx.Tx) error { return nil }); err != nil {
		return nil, err
	}
	out := &pb.ListRoutesResponse{Profile: s.Routes.Profile}
	for job, r := range s.Routes.Routes {
		out.Routes = append(out.Routes, &pb.Route{Job: job, Provider: r.Provider, Model: r.Model, Fallback: r.Fallback, ContextTokens: int64(r.ContextTokens), MaxOutputTokens: int64(r.MaxOutputTokens)})
	}
	slices.SortFunc(out.Routes, func(a, b *pb.Route) int { return strings.Compare(a.Job, b.Job) })
	return out, nil
}
