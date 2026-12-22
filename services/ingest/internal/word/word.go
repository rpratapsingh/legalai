// Package word reads stored Word files and makes edited copies of them.
//
// The files are untrusted, so a child process opens them; see package child. The
// edits and the text pass between the two through pipes, and nothing of them reaches
// a log or an error. A copy goes to quarantine, where uploads wait too, so it can be
// opened only after package reading has scanned it for malware.
package word

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	pb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/docx"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/services/ingest/internal/child"
)

const (
	wholeTime = 90 * time.Second      // for one file; the child's own limit counts only its work
	maxOut    = docx.MaxFile + 16<<20 // a copy, or all the text of a page
)

type Server struct {
	pb.UnimplementedWordServiceServer
	files *files.Store
}

func New(f *files.Store) *Server { return &Server{files: f} }

func (s *Server) ReadParagraphs(ctx context.Context, in *pb.ReadParagraphsRequest) (*pb.ReadParagraphsResponse, error) {
	project, e1 := uuid.Parse(in.ProjectId)
	document, e2 := uuid.Parse(in.DocumentId)
	if errors.Join(e1, e2) != nil || in.From < 0 {
		return nil, status.Error(codes.InvalidArgument, "send a project, a document and where to start")
	}
	out := &pb.ReadParagraphsResponse{}
	_, code, err := s.open(ctx, project, document, readOne, in, out)
	if err != nil {
		return nil, err
	}
	if out.Outcome = outcomes[code]; code != done {
		return &pb.ReadParagraphsResponse{Outcome: out.Outcome}, nil
	}
	return out, nil
}

func (s *Server) MakeEditedCopy(ctx context.Context, in *pb.MakeEditedCopyRequest) (*pb.MakeEditedCopyResponse, error) {
	project, e1 := uuid.Parse(in.ProjectId)
	document, e2 := uuid.Parse(in.DocumentId)
	fresh, e3 := uuid.Parse(in.NewDocumentId)
	if errors.Join(e1, e2, e3) != nil || fresh == uuid.Nil || fresh == document || in.Author == "" || in.At <= 0 || len(in.Edits) == 0 || len(in.Edits) > docx.MaxEdits {
		return nil, status.Error(codes.InvalidArgument, "send a project, a document, a new document, an author, a time and the edits")
	}
	to := files.Key(authz.From(ctx).FirmID(), project, fresh, "original")
	// A copy must never take the place of a file that is already there.
	if _, err := s.files.Get(ctx, s.files.Documents, to, 0); err == nil || errors.Is(err, files.ErrTooLarge) {
		return nil, status.Error(codes.AlreadyExists, "the new document already has a file")
	}
	out := &pb.MakeEditedCopyResponse{}
	edited, code, err := s.open(ctx, project, document, editOne, in, out)
	if err != nil {
		return nil, err
	}
	if out.Outcome = outcomes[code]; code != done {
		out.Bytes = 0
		return out, nil
	}
	if len(edited) == 0 {
		out.Outcome = pb.WordOutcome_WORD_OUTCOME_NOTHING_TO_DO
		return out, nil
	}
	if err := s.files.Put(ctx, s.files.Quarantine, to, bytes.NewReader(edited)); err != nil {
		return nil, failed(ctx, "store")
	}
	out.Bytes = int64(len(edited))
	return out, nil
}

// What the child is asked to do, and how it ends. Go itself uses 2 for a crash.
const (
	readOne = 'r'
	editOne = 'e'

	done       = 0
	broken     = 1
	unreadable = 3
	notWord    = 4
	tooBig     = 5
)

var outcomes = map[int]pb.WordOutcome{done: pb.WordOutcome_WORD_OUTCOME_DONE, unreadable: pb.WordOutcome_WORD_OUTCOME_UNREADABLE, notWord: pb.WordOutcome_WORD_OUTCOME_NOT_WORD, tooBig: pb.WordOutcome_WORD_OUTCOME_TOO_BIG}

// open fetches a checked file and hands it to a child with the request. It returns
// the copy that the child made, if any, and fills in the answer.
func (s *Server) open(ctx context.Context, project, document uuid.UUID, what byte, ask, answer proto.Message) ([]byte, int, error) {
	end, err := child.Turn(ctx)
	if err != nil {
		return nil, broken, status.FromContextError(err).Err()
	}
	defer end()
	// The firm comes from the signed identity, so no call can reach another firm's file.
	data, err := s.files.Get(ctx, s.files.Documents, files.Key(authz.From(ctx).FirmID(), project, document, "original"), docx.MaxFile)
	if errors.Is(err, files.ErrTooLarge) {
		return nil, tooBig, nil
	}
	if err != nil {
		return nil, broken, failed(ctx, "read")
	}
	sent, err := proto.Marshal(ask)
	if err != nil {
		return nil, broken, failed(ctx, "ask")
	}
	ctx, cancel := context.WithTimeout(ctx, wholeTime)
	defer cancel()
	head := binary.BigEndian.AppendUint32([]byte{what}, uint32(len(sent)))
	out, code, err := child.Run(ctx, ChildArg, io.MultiReader(bytes.NewReader(append(head, sent...)), bytes.NewReader(data)), maxOut)
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return nil, unreadable, nil // it would take as long the next time
	case err != nil || code == broken:
		return nil, broken, failed(ctx, "open")
	case outcomes[code] == 0:
		return nil, unreadable, nil // it crashed or used up its limits
	case code != done:
		return nil, code, nil
	}
	size := 0
	if len(out) >= 4 {
		size = int(binary.BigEndian.Uint32(out))
	}
	if len(out) < 4 || size > len(out)-4 || proto.Unmarshal(out[4:4+size], answer) != nil {
		return nil, broken, failed(ctx, "understand")
	}
	return out[4+size:], done, nil
}

// failed names the step and nothing else.
func failed(ctx context.Context, step string) error {
	slog.ErrorContext(ctx, "a Word file could not be handled", "step", step)
	return status.Error(codes.Unavailable, "try again")
}
