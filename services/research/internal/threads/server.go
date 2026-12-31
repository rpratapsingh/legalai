package threads

import (
	"context"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/researchv1"
	"legalai.local/legalai/libs/go/authz"
)

// Server lets the agents service put its tasks in a thread. Not in one that reads a second
// matter: what a task writes is open to everyone on its own matter.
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

func (s *Server) OpenThread(ctx context.Context, in *pb.OpenThreadRequest) (*pb.OpenThreadResponse, error) {
	id, e1 := uuid.Parse(in.ThreadId)
	matter, e2 := uuid.Parse(in.MatterId)
	if errors.Join(e1, e2) != nil || in.Title == "" {
		return nil, status.Error(codes.InvalidArgument, "send a thread, a matter and a title")
	}
	who := authz.From(ctx)
	if err := s.Threads.DB.Write(ctx, who, func(tx pgx.Tx) error {
		if err := alone(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO research.threads (id,firm_id,matter_id,title,created_by,has_task) VALUES ($1,$2,$3,$4,$5,true) ON CONFLICT (id) DO NOTHING`, id, who.FirmID(), matter, title(in.Title), who.PersonID()); err != nil {
			return err
		}
		// From now on no second matter is added: it would close the task to colleagues.
		if _, err := tx.Exec(ctx, `UPDATE research.threads SET has_task = true WHERE id=$1 AND matter_id=$2 AND NOT has_task AND second_matter_id IS NULL`, id, matter); err != nil {
			return err
		}
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM research.threads WHERE id=$1 AND matter_id=$2 AND has_task AND second_matter_id IS NULL`, id, matter).Scan(&one)
	}); err != nil {
		return nil, rpcerr.Status(ctx, "thread", err)
	}
	return &pb.OpenThreadResponse{}, nil
}

func (s *Server) ReadThread(ctx context.Context, in *pb.ReadThreadRequest) (*pb.ReadThreadResponse, error) {
	id, err := uuid.Parse(in.ThreadId)
	matter, bad := uuid.Parse(in.MatterId)
	if err != nil || bad != nil || in.Limit < 1 || in.Limit > 20 {
		return nil, status.Error(codes.InvalidArgument, "send a thread, its matter and a limit of 1 to 20")
	}
	out := &pb.ReadThreadResponse{}
	if err := s.Threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM research.threads WHERE id=$1 AND matter_id=$2 AND second_matter_id IS NULL`, id, matter).Scan(&one); err != nil {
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
		return nil, rpcerr.Status(ctx, "thread", err)
	}
	return out, nil
}
