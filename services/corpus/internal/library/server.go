package library

import (
	"context"
	"log/slog"
	"strings"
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
	found, keywordOnly, err := s.Library.SearchLaw(ctx, s.Models, q, int(in.Limit), in.Method)
	if err != nil {
		return nil, hide(ctx, "search", err)
	}
	return &cpb.SearchLawResponse{Passages: found, KeywordOnly: keywordOnly}, nil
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

func hide(ctx context.Context, what string, err error) error {
	if ctx.Err() != nil {
		return status.FromContextError(ctx.Err()).Err()
	}
	slog.ErrorContext(ctx, "law library call failed", "call", what, "error", err.Error())
	return status.Error(codes.Unavailable, "the law library is unavailable")
}
