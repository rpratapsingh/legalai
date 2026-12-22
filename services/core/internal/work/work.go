// Package work lets a long task continue as the person who started it, for as
// long as that person can still edit the project.
package work

import (
	"context"
	"crypto/ed25519"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
)

type Server struct {
	pb.UnimplementedWorkServiceServer
	pb.UnimplementedProjectServiceServer
	DB     *tenantdb.DB
	Key    ed25519.PrivateKey
	Word   ipb.WordServiceClient
	Reader Reader
}

// Guard asks for an identity on every ProjectService and LibraryService call. The job services hand
// identities out, so they cannot ask for one.
func Guard(key ed25519.PublicKey) grpc.UnaryServerInterceptor {
	need := authz.RequireGRPC(key)
	return func(ctx context.Context, in any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		service, _, _ := strings.Cut(strings.TrimPrefix(info.FullMethod, "/"), "/")
		if service == pb.ProjectService_ServiceDesc.ServiceName || service == pb.LibraryService_ServiceDesc.ServiceName {
			return need(ctx, in, info, next)
		}
		return next(ctx, in)
	}
}

func hide(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "42501" {
		return status.Error(codes.NotFound, "not found")
	}
	if pg != nil && pg.Code == "53400" {
		return status.Error(codes.ResourceExhausted, "the monthly limit is used up")
	}
	slog.ErrorContext(ctx, "work call failed")
	return status.Error(codes.Unavailable, "try again")
}

// StartWork is safe to repeat with the same ID.
func (s *Server) StartWork(ctx context.Context, in *pb.StartWorkRequest) (*pb.StartWorkResponse, error) {
	id, e1 := uuid.Parse(in.WorkId)
	project, e2 := uuid.Parse(in.ProjectId)
	if errors.Join(e1, e2) != nil {
		return nil, status.Error(codes.InvalidArgument, "send a work and a project ID")
	}
	if in.Kind != "" && !slices.Contains([]string{"task", "part", "table", "dates", "problems", "draft", "contract"}, in.Kind) {
		return nil, status.Error(codes.InvalidArgument, "say what is started")
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `INSERT INTO core.work (id,firm_id,project_id,started_by) VALUES ($1,$2,$3,$4) ON CONFLICT DO NOTHING`, id, who.FirmID(), project, who.UserID())
		if err != nil {
			return err
		}
		if done.RowsAffected() == 1 {
			if _, err := tx.Exec(ctx, `SELECT core.check_usage()`); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO core.audit_events (firm_id,user_id,project_id,action,detail) VALUES ($1,$2,$3,'work.started',jsonb_build_object('work',$4::uuid,'kind',$5::text))`, who.FirmID(), who.UserID(), project, id, in.Kind)
			return err
		}
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.work WHERE id=$1 AND project_id=$2`, id, project).Scan(&one)
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return &pb.StartWorkResponse{}, nil
}

func (s *Server) ListReadyDocuments(ctx context.Context, in *pb.ListReadyDocumentsRequest) (*pb.ListReadyDocumentsResponse, error) {
	project, err := uuid.Parse(in.ProjectId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a project ID")
	}
	out := &pb.ListReadyDocumentsResponse{}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, name, pages, ARRAY(SELECT (regexp_match(w, '^page ([0-9]+): could not be read'))[1]::int FROM jsonb_array_elements_text(warnings) w WHERE w ~ '^page [0-9]+: could not be read')
			FROM core.documents WHERE project_id=$1 AND status='ready' ORDER BY created_at, id`, project)
		if err != nil {
			return err
		}
		out.Documents, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.ReadyDocument, error) {
			d := &pb.ReadyDocument{}
			return d, row.Scan(&d.Id, &d.Name, &d.Pages, &d.UnreadPages)
		})
		return err
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return out, nil
}

// RecordExport is for anyone who can see the matter, viewers too.
func (s *Server) RecordExport(ctx context.Context, in *pb.RecordExportRequest) (*pb.RecordExportResponse, error) {
	project, err := uuid.Parse(in.ProjectId)
	known := (in.What == "table" || in.What == "chronology" || in.What == "findings" || in.What == "contract") && (in.Format == "excel" || in.Format == "word") || in.What == "draft" && in.Format == "word" || in.What == "contract" && in.Format == "addin"
	if _, bad := uuid.Parse(in.ItemId); err != nil || !known || in.ItemId != "" && bad != nil {
		return nil, status.Error(codes.InvalidArgument, "say which matter, what and in which format")
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.project_access WHERE project_id=$1 AND user_id=core.me()`, project).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.audit_events (firm_id,user_id,project_id,action,detail) VALUES ($1,$2,$3,'file.exported',jsonb_build_object('what',$4::text,'item',$5::text,'format',$6::text))`,
			who.FirmID(), who.UserID(), project, in.What, strings.ToLower(in.ItemId), in.Format)
		return err
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return &pb.RecordExportResponse{}, nil
}

func (s *Server) open(ctx context.Context, work string) (uuid.UUID, authz.AccessScope, *pb.OpenWorkResponse, error) {
	var who authz.AccessScope
	id, err := uuid.Parse(work)
	if err != nil {
		return id, who, nil, pgx.ErrNoRows
	}
	var firm, person, project uuid.UUID
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, person, project FROM core.open_work($1)`, id).Scan(&firm, &person, &project)
	}); err != nil {
		return id, who, nil, err
	}
	token, err := authz.Issue(s.Key, firm, person, time.Now())
	if err != nil {
		return id, who, nil, err
	}
	if who, err = authz.Verify(s.Key.Public().(ed25519.PublicKey), token); err != nil {
		return id, who, nil, err
	}
	return id, who, &pb.OpenWorkResponse{Scope: token, ProjectId: project.String()}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, project).Scan(&one)
	})
}

func (s *Server) OpenWork(ctx context.Context, in *pb.OpenWorkRequest) (*pb.OpenWorkResponse, error) {
	_, _, out, err := s.open(ctx, in.WorkId)
	if err != nil {
		return nil, hide(ctx, err)
	}
	return out, nil
}

// EndWork stops the identity being handed out again. Ending twice is fine.
func (s *Server) EndWork(ctx context.Context, in *pb.EndWorkRequest) (*pb.EndWorkResponse, error) {
	id, who, _, err := s.open(ctx, in.WorkId)
	if errors.Is(err, pgx.ErrNoRows) {
		return &pb.EndWorkResponse{}, nil
	}
	if err == nil {
		err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE core.work SET ended=true WHERE id=$1`, id)
			return err
		})
	}
	if err != nil {
		return nil, hide(ctx, err)
	}
	return &pb.EndWorkResponse{}, nil
}
