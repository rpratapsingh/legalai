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
	"os"
	"os/exec"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/files"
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
	turn  chan struct{} // one at a time, because a large file needs a lot of memory
}

func New(f *files.Store) *Server { return &Server{files: f, turn: make(chan struct{}, 1)} }

// Unlock stores an unlocked copy, which becomes the original once it is scanned.
// The file as it was received stays under "locked", because it may be evidence.
func (s *Server) Unlock(ctx context.Context, in *pb.UnlockRequest) (*pb.UnlockResponse, error) {
	project, e1 := uuid.Parse(in.ProjectId)
	document, e2 := uuid.Parse(in.DocumentId)
	if errors.Join(e1, e2) != nil || in.Password == "" {
		return nil, status.Error(codes.InvalidArgument, "send a project, a document and a password")
	}
	select {
	case s.turn <- struct{}{}:
		defer func() { <-s.turn }()
	case <-ctx.Done():
		return nil, status.FromContextError(ctx.Err()).Err()
	}
	// The firm comes from the signed identity, so no call can reach another firm's file.
	at := files.Key(authz.From(ctx).FirmID(), project, document, "")
	// A try that stopped halfway left the received file here, so it comes first.
	data, err := s.files.Get(ctx, s.files.Documents, at+"locked", maxFile)
	kept := err == nil
	if !kept {
		if data, err = s.files.Get(ctx, s.files.Documents, at+"original", maxFile); err != nil {
			return nil, failed("read")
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
		return nil, failed("open")
	}
	if !kept {
		if err := s.files.Put(ctx, s.files.Documents, at+"locked", bytes.NewReader(data)); err != nil {
			return nil, failed("keep")
		}
	}
	if err := s.files.Put(ctx, s.files.Documents, at+Unchecked, bytes.NewReader(open)); err != nil {
		return nil, failed("store")
	}
	return &pb.UnlockResponse{Outcome: pb.Outcome_OUTCOME_UNLOCKED, Bytes: int64(len(open))}, nil
}

// failed names the step and nothing else.
func failed(step string) error {
	slog.Error("unlock failed", "step", step)
	return status.Error(codes.Unavailable, "try again")
}

// run hands the password and the file to a child process and reads back the
// unlocked copy.
func run(ctx context.Context, data []byte, password string) ([]byte, int) {
	self, err := os.Executable()
	if err != nil {
		return nil, broken
	}
	head := binary.BigEndian.AppendUint32(nil, uint32(len(password)))
	child := exec.CommandContext(ctx, self, ChildArg)
	child.Env = []string{} // no keys or settings reach it
	child.Stdin = io.MultiReader(bytes.NewReader(append(head, password...)), bytes.NewReader(data))
	out := &capped{left: maxOut}
	child.Stdout = out
	err = child.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		return nil, broken
	case errors.As(err, &exit) && exit.ExitCode() == wrongPassword:
		return nil, wrongPassword
	case err != nil, !bytes.HasPrefix(out.Bytes(), []byte("%PDF-")):
		return nil, unreadable // it may also have crashed or used up its limits
	}
	return out.Bytes(), opened
}

// capped stops a small file from unpacking into an endless one.
type capped struct {
	bytes.Buffer
	left int
}

func (c *capped) Write(p []byte) (int, error) {
	if len(p) > c.left {
		return 0, files.ErrTooLarge
	}
	c.left -= len(p)
	return c.Buffer.Write(p)
}
