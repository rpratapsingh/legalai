// Package unlock opens a locked PDF with the password a lawyer typed.
//
// The password arrives in one call from core, goes to a child process through
// its input, and is gone when that process ends. It is never written down: not
// in a log, a table, a job, an error, a command line or a setting. The child is
// there because the file is untrusted, so a hostile one can harm only itself.
package unlock

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/services/ingest/internal/child"
	"legalai.local/legalai/services/ingest/internal/scan"
)

const (
	maxFile = 200 << 20 // what core lets people upload
	maxOut  = scan.Max  // nothing larger could be scanned
)

// Unchecked names an unlocked copy that nobody may open yet. The first malware
// scan could not see inside it, so package reading scans it again and only then
// makes it the original.
const Unchecked = "unlocked"

type Server struct {
	pb.UnimplementedUnlockServiceServer
	files *files.Store
}

func New(f *files.Store) *Server { return &Server{files: f} }

// Unlock stores an unlocked copy, which becomes the original once it is scanned.
// The file as it was received stays under "locked", because it may be evidence.
func (s *Server) Unlock(ctx context.Context, in *pb.UnlockRequest) (*pb.UnlockResponse, error) {
	project, e1 := uuid.Parse(in.ProjectId)
	document, e2 := uuid.Parse(in.DocumentId)
	if errors.Join(e1, e2) != nil || in.Password == "" {
		return nil, status.Error(codes.InvalidArgument, "send a project, a document and a password")
	}
	done, err := child.Turn(ctx)
	if err != nil {
		return nil, status.FromContextError(err).Err()
	}
	defer done()
	// The firm comes from the signed identity, so no call can reach another firm's file.
	at := files.Key(authz.From(ctx).FirmID(), project, document, "")
	// A try that stopped halfway left the received file here, so it comes first.
	data, err := s.files.Get(ctx, s.files.Documents, at+"locked", maxFile)
	kept := err == nil
	if !kept {
		if data, err = s.files.Get(ctx, s.files.Documents, at+"original", maxFile); err != nil {
			return nil, failed(ctx, "read")
		}
	}
	open, code := run(ctx, data, in.Password)
	switch code {
	case opened:
	case wrongPassword:
		return &pb.UnlockResponse{Outcome: pb.Outcome_OUTCOME_WRONG_PASSWORD}, nil
	case unreadable:
		return &pb.UnlockResponse{Outcome: pb.Outcome_OUTCOME_UNREADABLE}, nil
	default:
		return nil, failed(ctx, "open")
	}
	if !kept {
		if err := s.files.Put(ctx, s.files.Documents, at+"locked", bytes.NewReader(data)); err != nil {
			return nil, failed(ctx, "keep")
		}
	}
	if err := s.files.Put(ctx, s.files.Documents, at+Unchecked, bytes.NewReader(open)); err != nil {
		return nil, failed(ctx, "store")
	}
	return &pb.UnlockResponse{Outcome: pb.Outcome_OUTCOME_UNLOCKED, Bytes: int64(len(open))}, nil
}

// failed names the step and nothing else.
func failed(ctx context.Context, step string) error {
	slog.ErrorContext(ctx, "unlock failed", "step", step)
	return status.Error(codes.Unavailable, "try again")
}

// run hands the password and the file to a child process and reads back the
// unlocked copy.
func run(ctx context.Context, data []byte, password string) ([]byte, int) {
	head := binary.BigEndian.AppendUint32(nil, uint32(len(password)))
	out, code, err := child.Run(ctx, ChildArg, io.MultiReader(bytes.NewReader(append(head, password...)), bytes.NewReader(data)), maxOut)
	switch {
	case err != nil:
		return nil, broken
	case code == wrongPassword:
		return nil, wrongPassword
	case code != opened, !bytes.HasPrefix(out, []byte("%PDF-")):
		return nil, unreadable // it may also have crashed or used up its limits
	}
	return out, opened
}
