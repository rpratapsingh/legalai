// Package work lets a long task continue as the person who started it, for as
// long as that person can still edit the matter.
package work

import (
	"context"
	"crypto/ed25519"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/usage"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	ipb "legalai.local/legalai/contracts/gen/go/ingestv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
)

type Server struct {
	pb.UnimplementedWorkServiceServer
	pb.UnimplementedMatterServiceServer
	DB     *firmdb.DB
	Key    ed25519.PrivateKey
	Word   ipb.WordServiceClient
	Reader Reader
}

// Guard asks for an identity on every call that acts as a person. The job services
// hand identities out, so they cannot ask for one.
func Guard(key ed25519.PublicKey) grpc.UnaryServerInterceptor {
	need := authz.RequireGRPC(key)
	return func(ctx context.Context, in any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		service, _, _ := strings.Cut(strings.TrimPrefix(info.FullMethod, "/"), "/")
		if service == pb.MatterService_ServiceDesc.ServiceName || service == pb.LibraryService_ServiceDesc.ServiceName ||
			service == pb.ActivityService_ServiceDesc.ServiceName || service == pb.DecisionService_ServiceDesc.ServiceName ||
			service == pb.PreferenceService_ServiceDesc.ServiceName || service == pb.OutsideService_ServiceDesc.ServiceName {
			return need(ctx, in, info, next)
		}
		return next(ctx, in)
	}
}

// StartWork is safe to repeat with the same ID.
func (s *Server) StartWork(ctx context.Context, in *pb.StartWorkRequest) (*pb.StartWorkResponse, error) {
	id, e1 := uuid.Parse(in.WorkId)
	matter, e2 := uuid.Parse(in.MatterId)
	if errors.Join(e1, e2) != nil {
		return nil, status.Error(codes.InvalidArgument, "send a work and a matter ID")
	}
	if in.Kind != "" && !slices.Contains([]string{"task", "part", "table", "dates", "problems", "draft", "contract", "brief", "relations"}, in.Kind) {
		return nil, status.Error(codes.InvalidArgument, "say what is started")
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		done, err := tx.Exec(ctx, `INSERT INTO core.work (id,firm_id,matter_id,started_by,kind) VALUES ($1,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, id, who.FirmID(), matter, who.PersonID(), in.Kind)
		if err != nil {
			return err
		}
		if done.RowsAffected() == 1 {
			if err := usage.Check(ctx, tx); err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,'work.started',jsonb_build_object('work',$4::uuid,'kind',$5::text))`, who.FirmID(), who.PersonID(), matter, id, in.Kind)
			return err
		}
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM core.work WHERE id=$1 AND matter_id=$2`, id, matter).Scan(&one)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return &pb.StartWorkResponse{}, nil
}

func (s *Server) ListReadyFiles(ctx context.Context, in *pb.ListReadyFilesRequest) (*pb.ListReadyFilesResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter ID")
	}
	out := &pb.ListReadyFilesResponse{}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text, name, pages, ARRAY(SELECT (regexp_match(w, '^page ([0-9]+): could not be read'))[1]::int FROM jsonb_array_elements_text(warnings) w WHERE w ~ '^page [0-9]+: could not be read'),
			coalesce((SELECT (extract(epoch FROM s.at) * 1000000)::bigint FROM core.file_steps s WHERE s.firm_id = files.firm_id AND s.file_id = files.id AND s.step = 'ready'), 0),
			title, coalesce(doc_date::text, ''), doc_type, summary, coalesce(part_of::text, '')
			FROM core.files WHERE matter_id=$1 AND status='ready' ORDER BY created_at, id`, matter)
		if err != nil {
			return err
		}
		out.Files, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.ReadyFile, error) {
			d := &pb.ReadyFile{}
			return d, row.Scan(&d.Id, &d.Name, &d.Pages, &d.UnreadPages, &d.ReadyAt, &d.Title, &d.Date, &d.Type, &d.Summary, &d.PartOf)
		})
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

// GetSides says who is on which side, for work that must argue from one of them.
func (s *Server) GetSides(ctx context.Context, in *pb.GetSidesRequest) (*pb.GetSidesResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter ID")
	}
	out := &pb.GetSidesResponse{}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT c.name, m.our_side, coalesce(m.opposing_party, '') FROM core.matters m JOIN core.clients c ON c.id=m.client_id WHERE m.id=$1`, matter).
			Scan(&out.Client, &out.OurSide, &out.OpposingParty)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

// RecordExport is for anyone who can see the matter, viewers too.
func (s *Server) RecordExport(ctx context.Context, in *pb.RecordExportRequest) (*pb.RecordExportResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	known := (in.What == "table" || in.What == "chronology" || in.What == "findings" || in.What == "contract") && (in.Format == "excel" || in.Format == "word") || (in.What == "draft" || in.What == "written_document") && in.Format == "word" || in.What == "contract" && in.Format == "addin"
	if _, bad := uuid.Parse(in.ItemId); err != nil || !known || in.ItemId != "" && bad != nil {
		return nil, status.Error(codes.InvalidArgument, "say which matter, what and in which format")
	}
	who := authz.From(ctx)
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id=$1 AND person_id=core.me()`, matter).Scan(&one); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO core.activity (firm_id,person_id,matter_id,action,detail) VALUES ($1,$2,$3,'file.exported',jsonb_build_object('what',$4::text,'item',$5::text,'format',$6::text))`,
			who.FirmID(), who.PersonID(), matter, in.What, strings.ToLower(in.ItemId), in.Format)
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return &pb.RecordExportResponse{}, nil
}

func (s *Server) open(ctx context.Context, work string) (uuid.UUID, authz.AccessScope, *pb.OpenWorkResponse, error) {
	var who authz.AccessScope
	id, err := uuid.Parse(work)
	if err != nil {
		return id, who, nil, pgx.ErrNoRows
	}
	var firm, person, matter uuid.UUID
	if err := s.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT firm, person, matter FROM core.open_work($1)`, id).Scan(&firm, &person, &matter)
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
	return id, who, &pb.OpenWorkResponse{Scope: token, MatterId: matter.String()}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 WHERE core.can_edit($1)`, matter).Scan(&one)
	})
}

func (s *Server) OpenWork(ctx context.Context, in *pb.OpenWorkRequest) (*pb.OpenWorkResponse, error) {
	_, _, out, err := s.open(ctx, in.WorkId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

// BeginBrief says whether legalAI may go over the whole matter now. A lawyer who
// asked for it needs only the monthly limit; otherwise the firm must also let
// legalAI work by itself. While files are still being read it does not begin.
func (s *Server) BeginBrief(ctx context.Context, in *pb.BeginBriefRequest) (*pb.BeginBriefResponse, error) {
	id, who, opened, err := s.open(ctx, in.WorkId)
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	out := &pb.BeginBriefResponse{}
	err = s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT $1 OR auto_work FROM core.firms WHERE id = core.my_firm()`, in.Asked).Scan(&out.May); err != nil || !out.May {
			return err
		}
		if err := usage.Check(ctx, tx); err != nil {
			out.May = false
			if errors.Is(err, rpcerr.ErrOverLimit) {
				return nil
			}
			return err
		}
		// A file whose upload never finished stops counting after an hour.
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.files WHERE matter_id = $1 AND (status IN ('checking','reading','indexing')
			OR status = 'uploading' AND created_at > now() - interval '1 hour')`, opened.MatterId).Scan(&out.Reading); err != nil || out.Reading > 0 {
			return err
		}
		done, err := tx.Exec(ctx, `UPDATE core.work SET begun = true WHERE id = $1 AND kind = 'brief'`, id)
		out.Begun = err == nil && done.RowsAffected() == 1
		return err
	})
	if err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return out, nil
}

// CheckLimit is for a model call that belongs to no matter yet.
func (s *Server) CheckLimit(ctx context.Context, _ *pb.CheckLimitRequest) (*pb.CheckLimitResponse, error) {
	if err := s.DB.Read(ctx, authz.From(ctx), func(tx pgx.Tx) error { return usage.Check(ctx, tx) }); err != nil {
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return &pb.CheckLimitResponse{}, nil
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
		return nil, rpcerr.Status(ctx, "work", err)
	}
	return &pb.EndWorkResponse{}, nil
}
