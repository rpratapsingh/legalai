package work

import (
	"context"
	"unicode/utf8"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/outside"
)

// Outside is for agents: the searches of a plan that a lawyer approved.
type Outside struct {
	pb.UnimplementedOutsideServiceServer
	Gate *outside.Gate
}

const mostSearch = 300 // letters

func (o *Outside) ListOutsideSources(ctx context.Context, in *pb.ListOutsideSourcesRequest) (*pb.ListOutsideSourcesResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter ID")
	}
	all, err := o.Gate.Allowed(ctx, &matter)
	if err != nil {
		return nil, rpcerr.Status(ctx, "outside sources", err)
	}
	out := &pb.ListOutsideSourcesResponse{}
	for _, x := range all {
		if x.Kind == "court" {
			continue
		}
		s := &pb.OutsideSource{Id: x.Id, Name: x.Name}
		for _, c := range x.Courts {
			s.Courts = append(s.Courts, &pb.OutsideCourt{Id: c.Id, Name: c.Name})
		}
		out.Sources = append(out.Sources, s)
	}
	return out, nil
}

func (o *Outside) CleanSearch(ctx context.Context, in *pb.CleanSearchRequest) (*pb.CleanSearchResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil || utf8.RuneCountInString(in.Words) > mostSearch {
		return nil, status.Error(codes.InvalidArgument, "send a matter ID and a short search")
	}
	c, err := o.Gate.Clean(ctx, matter, in.Words)
	if err != nil {
		return nil, rpcerr.Status(ctx, "cleaning a search", err)
	}
	if !c.Enough() {
		c.Words = ""
	}
	return &pb.CleanSearchResponse{Words: c.Words, TakenOut: c.Taken}, nil
}

func (o *Outside) SendSearch(ctx context.Context, in *pb.SendSearchRequest) (*pb.SendSearchResponse, error) {
	id, e1 := uuid.Parse(in.Id)
	matter, e2 := uuid.Parse(in.MatterId)
	if e1 != nil || e2 != nil || utf8.RuneCountInString(in.Words) > mostSearch || len(in.Source) > 60 || len(in.Court) > 60 || in.Held != "" && in.Held != outside.Points && in.Held != outside.Unchecked {
		return nil, status.Error(codes.InvalidArgument, "send an ID, a matter ID, a source and a short search")
	}
	r, err := o.Gate.Send(ctx, outside.Search{ID: id, Matter: matter, Source: in.Source, Court: in.Court, Words: in.Words, Held: in.Held})
	if err != nil {
		return nil, rpcerr.Status(ctx, "an outside search", err)
	}
	out := &pb.SendSearchResponse{State: r.State, Reason: r.Reason}
	for _, l := range r.Leads {
		out.Leads = append(out.Leads, &pb.OutsideLead{Title: l.Title, Detail: l.Detail, Link: l.Link})
	}
	return out, nil
}
