package threads

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
)

// Server lets the agents service put its tasks in a thread.
type Server struct {
	pb.UnimplementedThreadServiceServer
	Threads *Service
}

func title(text string) string {
	t := []rune(text)
	if len(t) > 80 {
		t = append(t[:79], '…')
	}
	return string(t)
}

func hide(ctx context.Context, err error) error {
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || errors.As(err, &pg) && pg.Code == "42501" {
		return status.Error(codes.NotFound, "not found")
	}
	slog.ErrorContext(ctx, "a thread call failed")
	return status.Error(codes.Unavailable, "try again")
}

func (s *Server) OpenThread(ctx context.Context, in *pb.OpenThreadRequest) (*pb.OpenThreadResponse, error) {
	id, e1 := uuid.Parse(in.ThreadId)
	project, e2 := uuid.Parse(in.ProjectId)
	if errors.Join(e1, e2) != nil || in.Title == "" {
		return nil, status.Error(codes.InvalidArgument, "send a thread, a project and a title")
	}
	who := authz.From(ctx)
	if err := s.Threads.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO research.threads (id,firm_id,project_id,title,created_by) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, id, who.FirmID(), project, title(in.Title), who.UserID()); err != nil {
			return err
		}
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM research.threads WHERE id=$1 AND project_id=$2`, id, project).Scan(&one)
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return &pb.OpenThreadResponse{}, nil
}

func (s *Server) ReadThread(ctx context.Context, in *pb.ReadThreadRequest) (*pb.ReadThreadResponse, error) {
	id, err := uuid.Parse(in.ThreadId)
	if err != nil || in.Limit < 1 || in.Limit > 20 {
		return nil, status.Error(codes.InvalidArgument, "send a thread and a limit of 1 to 20")
	}
	out := &pb.ReadThreadResponse{}
	if err := s.Threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM research.threads WHERE id=$1`, id).Scan(&one); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT body, answer FROM (SELECT q.body, q.asked_at, string_agg(p.body, E'\n' ORDER BY p.ordinal) AS answer FROM research.questions q
			JOIN research.paragraphs p ON p.question_id=q.id WHERE q.thread_id=$1 AND q.status='answered' GROUP BY q.id ORDER BY q.asked_at DESC LIMIT $2) x ORDER BY asked_at`, id, in.Limit)
		if err != nil {
			return err
		}
		out.Exchanges, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (*pb.Exchange, error) {
			e := &pb.Exchange{}
			return e, row.Scan(&e.Question, &e.Answer)
		})
		return err
	}); err != nil {
		return nil, hide(ctx, err)
	}
	return out, nil
}
