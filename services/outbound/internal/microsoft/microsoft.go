// Package microsoft answers core's questions about SharePoint and OneDrive for work.
// It keeps nothing: a file's bytes go straight on to our own quarantine.
package microsoft

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/outboundv1"
	"legalai.local/legalai/libs/go/graph"
	"legalai.local/legalai/services/outbound/internal/sources"
)

type Server struct {
	pb.UnimplementedMicrosoftServiceServer
	graph *graph.Client
	store *http.Client // for our own storage, which is inside our network
}

// New uses Microsoft's own addresses. at names a stand-in, and works only when local.
// Without an ID there is nothing to sign in to; links for anyone still work.
func New(id, at string, local bool) *Server {
	stay := func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	guarded := sources.Guarded(local)
	guarded.DisableCompression = true // a packed reply would hide how long the file is
	c := &graph.Client{HTTP: &http.Client{Transport: guarded, CheckRedirect: stay}, SignIn: graph.SignIn, Files: graph.Files, ID: id}
	if local && at != "" {
		c.SignIn, c.Files, c.Local = at, at+"/v1.0", true
	}
	return &Server{graph: c, store: &http.Client{CheckRedirect: stay}}
}

// problems are the ends that a person can do something about.
var problems = map[error]string{graph.ErrWaiting: "waiting", graph.ErrDeclined: "declined", graph.ErrExpired: "expired", graph.ErrSignedOut: "signed_out",
	graph.ErrNoAccess: "no_access", graph.ErrNotALink: "not_a_link", graph.ErrTooMany: "too_many", graph.ErrNeedsSignIn: "needs_account"}

// end tells a problem from a failure. Neither says anything about the link.
func end(ctx context.Context, step string, err error) (string, error) {
	if err == nil {
		return "", nil
	}
	for known, word := range problems {
		if errors.Is(err, known) {
			return word, nil
		}
	}
	slog.WarnContext(ctx, "Microsoft gave no answer", "step", step)
	return "", status.Error(codes.Unavailable, "Microsoft gave no answer")
}

func tenant(name string) string {
	if name == "" {
		return graph.AnyCompany
	}
	return name
}

func (s *Server) StartSignIn(ctx context.Context, in *pb.StartSignInRequest) (*pb.StartSignInResponse, error) {
	if s.graph.ID == "" {
		return nil, status.Error(codes.FailedPrecondition, "legalAI is not registered with Microsoft here")
	}
	c, err := s.graph.Start(ctx, tenant(in.Tenant))
	if _, err := end(ctx, "start sign-in", err); err != nil {
		return nil, err
	}
	return &pb.StartSignInResponse{DeviceCode: c.Device, UserCode: c.User, Address: c.Address, Seconds: int32(c.Life / time.Second), Pause: int32(c.Pause / time.Second)}, nil
}

func (s *Server) FinishSignIn(ctx context.Context, in *pb.FinishSignInRequest) (*pb.FinishSignInResponse, error) {
	k, err := s.graph.Finish(ctx, tenant(in.Tenant), in.DeviceCode)
	problem, err := end(ctx, "finish sign-in", err)
	return &pb.FinishSignInResponse{Keys: keys(k), Problem: problem}, err
}

func (s *Server) RenewKeys(ctx context.Context, in *pb.RenewKeysRequest) (*pb.RenewKeysResponse, error) {
	k, err := s.graph.Renew(ctx, tenant(in.Tenant), in.Refresh)
	problem, err := end(ctx, "renew", err)
	return &pb.RenewKeysResponse{Keys: keys(k), Problem: problem}, err
}

func keys(k graph.Keys) *pb.MicrosoftKeys {
	return &pb.MicrosoftKeys{Access: k.Access, Refresh: k.Refresh, Seconds: int32(k.Life / time.Second), Tenant: k.Tenant, Addresses: k.Addresses}
}

func (s *Server) LookAtLink(ctx context.Context, in *pb.LookAtLinkRequest) (*pb.LookAtLinkResponse, error) {
	if in.Access == "" {
		body, name, size, err := s.graph.OpenLink(ctx, in.Link)
		problem, err := end(ctx, "look at an open link", err)
		if err != nil || problem != "" {
			return &pb.LookAtLinkResponse{Problem: problem}, err
		}
		_ = body.Close() // only its name and size are wanted now
		return &pb.LookAtLinkResponse{Files: []*pb.LinkedFile{{Name: name, Bytes: max(size, 0)}}}, nil
	}
	all, err := s.graph.Look(ctx, in.Access, in.Link)
	problem, err := end(ctx, "look at a link", err)
	if err != nil {
		return nil, err
	}
	out := &pb.LookAtLinkResponse{Problem: problem}
	for _, x := range all {
		out.Files = append(out.Files, &pb.LinkedFile{Drive: x.Drive, Id: x.ID, Name: x.Name, Path: x.Path, Bytes: x.Bytes, Page: x.Page, Malware: x.Malware})
	}
	return out, nil
}

func (s *Server) FetchFile(ctx context.Context, in *pb.FetchFileRequest) (*pb.FetchFileResponse, error) {
	var body io.ReadCloser
	var size int64
	var err error
	if in.Link != "" {
		body, _, size, err = s.graph.OpenLink(ctx, in.Link)
	} else {
		body, size, err = s.graph.Open(ctx, in.Access, in.Drive, in.Id)
	}
	problem, err := end(ctx, "fetch a file", err)
	if err != nil || problem != "" {
		return &pb.FetchFileResponse{Problem: problem}, err
	}
	defer body.Close()
	// Microsoft's listing can be out of date, so the size that counts is the download's own.
	if size < 0 {
		size = in.ExpectedBytes
	}
	switch {
	case size <= 0:
		return &pb.FetchFileResponse{Problem: "empty"}, nil
	case size > in.MostBytes:
		return &pb.FetchFileResponse{Problem: "too_big"}, nil
	}
	put, err := http.NewRequestWithContext(ctx, http.MethodPut, in.UploadUrl, io.LimitReader(body, size))
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "no place to put the file")
	}
	put.ContentLength = size
	reply, err := s.store.Do(put)
	if err != nil {
		slog.WarnContext(ctx, "a file from Microsoft did not reach storage")
		return nil, status.Error(codes.Unavailable, "the file did not reach storage")
	}
	defer reply.Body.Close()
	if reply.StatusCode != http.StatusOK {
		slog.WarnContext(ctx, "storage refused a file from Microsoft", "status", reply.StatusCode)
		return nil, status.Error(codes.Unavailable, "the file did not reach storage")
	}
	// Only when Microsoft gave no length: a file that grew since would be cut short.
	if n, _ := body.Read(make([]byte, 1)); n > 0 {
		return &pb.FetchFileResponse{Problem: "changed"}, nil
	}
	return &pb.FetchFileResponse{Bytes: size}, nil
}
