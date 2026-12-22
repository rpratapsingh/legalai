// Package documents lets background jobs continue someone's upload, for as long
// as that person still has access.
package documents

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
)

type Server struct {
	pb.UnimplementedDocumentJobServiceServer
	DB  *tenantdb.DB
	Key ed25519.PrivateKey
}

func (s *Server) open(ctx context.Context, document string) (uuid.UUID, authz.AccessScope, *pb.OpenJobResponse, error) {
	id, err := uuid.Parse(document)
	if err != nil {
		return id, authz.AccessScope{}, nil, pgx.ErrNoRows
	}
	var firm, person, project uuid.UUID
	out := &pb.OpenJobResponse{}
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, person, project, file_name, size FROM core.document_job($1)`, id).Scan(&firm, &person, &project, &out.Name, &out.Bytes)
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
	out.Scope, out.FirmId, out.ProjectId = token, firm.String(), project.String()
	// The person may have been removed or walled off since the upload began.
	return id, who, out, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, project).Scan(&one)
	})
}

func hide(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "P0002" {
		return status.Error(codes.NotFound, "no such job")
	}
	slog.ErrorContext(ctx, "document job call failed")
	return status.Error(codes.Unavailable, "try again")
}

func (s *Server) OpenJob(ctx context.Context, in *pb.OpenJobRequest) (*pb.OpenJobResponse, error) {
	_, _, out, err := s.open(ctx, in.DocumentId)
	if err != nil {
		return nil, hide(ctx, err)
	}
	return out, nil
}

func (s *Server) ReportProgress(ctx context.Context, in *pb.ReportProgressRequest) (*pb.ReportProgressResponse, error) {
	id, who, _, err := s.open(ctx, in.DocumentId)
	if err != nil {
		return nil, hide(ctx, err)
	}
	var warnings []byte
	if in.Warnings != nil {
		warnings, _ = json.Marshal(in.Warnings)
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `SELECT core.document_progress($1,$2,$3,$4,$5)`, id, in.Status, in.Problem, in.Pages, warnings)
		return err
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return &pb.ReportProgressResponse{}, nil
}
