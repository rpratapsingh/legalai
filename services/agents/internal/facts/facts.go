// Package facts keeps a matter's saved case facts: who may see them, which ones a
// thread uses, and whether a new one disagrees with what is saved.
package facts

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	pb "legalai.local/legalai/contracts/gen/go/agentsv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Most is how many saved facts a matter may keep. All of them are held against a
// new one, and a task is told every one, so they have to stay few.
const Most = 50

// Source is a passage of the matter's files that a fact came from.
type Source struct {
	PassageID string `json:"passageId"`
	Title     string `json:"title"`
	Page      int    `json:"page"`
}

// Fact is one saved fact. Without sources it is in a lawyer's own words.
type Fact struct {
	ID      uuid.UUID
	Text    string
	Sources []Source
}

// Saved lists the facts this person's work in a thread uses, oldest first. The
// row rules show each person only their own choices of what to leave out.
func Saved(ctx context.Context, tx pgx.Tx, matter uuid.UUID, thread *uuid.UUID) ([]Fact, error) {
	rows, err := tx.Query(ctx, `SELECT f.id, f.text, f.sources FROM agents.facts f WHERE f.matter_id = $1 AND f.state = 'saved'
		AND NOT EXISTS (SELECT 1 FROM agents.facts_left_out o WHERE o.fact_id = f.id AND o.thread_id = $2) ORDER BY f.created_at, f.id LIMIT $3`, matter, thread, Most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Fact])
}

// Server is for the research service, as the person asking.
type Server struct {
	pb.UnimplementedFactServiceServer
	DB *firmdb.DB
}

func (s *Server) ListFacts(ctx context.Context, in *pb.ListFactsRequest) (*pb.ListFactsResponse, error) {
	matter, err := uuid.Parse(in.MatterId)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send a matter")
	}
	var thread *uuid.UUID
	if in.ThreadId != "" {
		id, err := uuid.Parse(in.ThreadId)
		if err != nil {
			return nil, status.Error(codes.InvalidArgument, "the thread is not an ID")
		}
		thread = &id
	}
	out := &pb.ListFactsResponse{}
	// On the main database: a fact left out a moment ago must stay out.
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM core.matter_access WHERE matter_id = $1`, matter).Scan(&one); err != nil {
			return err
		}
		all, err := Saved(ctx, tx, matter, thread)
		for _, f := range all {
			fact := &pb.Fact{Id: f.ID.String(), Text: f.Text}
			for _, from := range f.Sources {
				fact.PassageIds = append(fact.PassageIds, from.PassageID)
			}
			out.Facts = append(out.Facts, fact)
		}
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "facts", err)
	}
	return out, nil
}
