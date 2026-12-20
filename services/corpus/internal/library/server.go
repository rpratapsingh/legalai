package library

import (
	"context"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	cpb "legalai.local/legalai/contracts/gen/go/corpusv1"
	pb "legalai.local/legalai/contracts/gen/go/modelgwv1"
)

type Server struct {
	cpb.UnimplementedCorpusServiceServer
	Library *Library
	Models  pb.ModelGatewayServiceClient
}

func (s *Server) SearchLaw(ctx context.Context, in *cpb.SearchLawRequest) (*cpb.SearchLawResponse, error) {
	q := strings.TrimSpace(in.Query)
	if q == "" || utf8.RuneCountInString(q) > 2000 || in.Limit < 1 || in.Limit > candidates {
		return nil, status.Error(codes.InvalidArgument, "send a query of up to 2,000 characters and a limit of 1 to 50")
	}
	found, keywordOnly, closeness, err := s.Library.SearchLaw(ctx, s.Models, q, int(in.Limit), in.Method)
	if err != nil {
		return nil, hide(ctx, "search", err)
	}
	return &cpb.SearchLawResponse{Passages: found, KeywordOnly: keywordOnly, Closeness: closeness}, nil
}

func (s *Server) GetPassages(ctx context.Context, in *cpb.GetPassagesRequest) (*cpb.GetPassagesResponse, error) {
	if len(in.Ids) > 200 {
		return nil, status.Error(codes.InvalidArgument, "ask for up to 200 passages")
	}
	found, err := s.Library.Passages(ctx, in.Ids)
	if err != nil {
		return nil, hide(ctx, "passages", err)
	}
	return &cpb.GetPassagesResponse{Passages: found}, nil
}

func (s *Server) GetContext(ctx context.Context, in *cpb.GetContextRequest) (*cpb.GetContextResponse, error) {
	id, err := uuid.Parse(in.Id)
	if err != nil {
		return &cpb.GetContextResponse{}, nil
	}
	ids, err := s.Library.around(ctx, id)
	if err != nil {
		return nil, hide(ctx, "context", err)
	}
	found, err := s.Library.Passages(ctx, ids)
	if err != nil {
		return nil, hide(ctx, "context", err)
	}
	return &cpb.GetContextResponse{Passages: found}, nil
}

func (s *Server) GetTreatment(ctx context.Context, in *cpb.GetTreatmentRequest) (*cpb.GetTreatmentResponse, error) {
	if len(in.PassageIds) > 200 {
		return nil, status.Error(codes.InvalidArgument, "ask for up to 200 passages")
	}
	ids := make([]uuid.UUID, 0, len(in.PassageIds))
	for _, p := range in.PassageIds {
		if k, err := uuid.Parse(p); err == nil {
			ids = append(ids, k)
		}
	}
	found, cover, err := s.Library.Treatment(ctx, ids)
	if err != nil {
		return nil, hide(ctx, "treatment", err)
	}
	out := &cpb.GetTreatmentResponse{ByPassage: map[string]*cpb.Treatment{}, JudgmentsChecked: int32(cover.Judgments)}
	if cover.Judgments > 0 {
		out.CheckedUntil = cover.Latest.Format(time.DateOnly)
	}
	named := func(b *Brief) *cpb.Judgment {
		if b == nil {
			return nil
		}
		return &cpb.Judgment{Title: b.Title, Citations: b.Citations, Decided: b.Decided.Format(time.DateOnly), BenchSize: int32(b.Bench)}
	}
	for id, t := range found {
		x := &cpb.Treatment{FollowedBy: int32(t.Followed), DistinguishedBy: int32(t.Distinguished)}
		for _, l := range t.Later {
			x.Negative = append(x.Negative, &cpb.LaterEvent{Kind: l.Kind, Confirmed: l.Confirmed, SmallerBench: l.SmallerBench, By: named(l.By), FoundIn: named(&l.In),
				PassageId: l.Passage.String(), Paragraph: int32(l.Paragraph), Page: int32(l.Page), Sentence: l.Sentence})
		}
		out.ByPassage[id.String()] = x
	}
	return out, nil
}

func hide(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	slog.ErrorContext(ctx, "law library call failed", "call", what, "error", err.Error())
	return status.Error(codes.Unavailable, "the law library is unavailable")
}
