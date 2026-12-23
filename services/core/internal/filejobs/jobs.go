// Package filejobs lets background jobs continue someone's upload, for as long
// as that person still has access.
package filejobs

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
)

type Server struct {
	pb.UnimplementedFileJobServiceServer
	DB  *firmdb.DB
	Key ed25519.PrivateKey
}

func (s *Server) open(ctx context.Context, document string) (uuid.UUID, authz.AccessScope, *pb.OpenJobResponse, error) {
	id, err := uuid.Parse(document)
	if err != nil {
		return id, authz.AccessScope{}, nil, pgx.ErrNoRows
	}
	var firm, person, matter uuid.UUID
	out := &pb.OpenJobResponse{}
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, person, matter, file_name, size FROM core.file_job($1)`, id).Scan(&firm, &person, &matter, &out.Name, &out.Bytes)
	}); err != nil {
		return id, authz.AccessScope{}, nil, err
	}
	token, err := authz.Issue(s.Key, firm, person, time.Now())
	if err != nil {
		return id, authz.AccessScope{}, nil, err
	}
	who, err := authz.Verify(s.Key.Public().(ed25519.PublicKey), token)
	if err != nil {
		return id, who, nil, err
	}
	out.Scope, out.FirmId, out.MatterId = token, firm.String(), matter.String()
	// The person may have been removed or walled off since the upload began.
	return id, who, out, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, matter).Scan(&one)
	})
}

func (s *Server) OpenJob(ctx context.Context, in *pb.OpenJobRequest) (*pb.OpenJobResponse, error) {
	_, _, out, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}

func (s *Server) ReportProgress(ctx context.Context, in *pb.ReportProgressRequest) (*pb.ReportProgressResponse, error) {
	id, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	var warnings []byte
	if in.Warnings != nil {
		warnings, _ = json.Marshal(in.Warnings)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT core.file_progress($1,$2,$3,$4,$5)`, id, in.Status, in.Problem, in.Pages, warnings)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return &pb.ReportProgressResponse{}, nil
}

// NoteFingerprint keeps the SHA-256 of a file's bytes and says which file of the
// same matter, if any, has the same bytes. The fingerprint is never logged.
func (s *Server) NoteFingerprint(ctx context.Context, in *pb.NoteFingerprintRequest) (*pb.NoteFingerprintResponse, error) {
	if len(in.Sha256) != sha256.Size {
		return nil, status.Error(codes.InvalidArgument, "a fingerprint is 32 bytes")
	}
	id, who, _, err := s.open(ctx, in.FileId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	out := &pb.NoteFingerprintResponse{}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var same *uuid.UUID
		err := tx.QueryRow(ctx, `SELECT same_as FROM core.file_fingerprint($1,$2)`, id, in.Sha256).Scan(&same)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if same != nil {
			out.SameAs = same.String()
		}
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "file job", err)
	}
	return out, nil
}
