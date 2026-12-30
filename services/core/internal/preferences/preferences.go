// Package preferences keeps how one person likes answers written, and hands it to the
// services that write them together with the firm's review rules.
package preferences

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	pb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/rpcerr"
	"legalai.local/legalai/services/core/internal/reviewrules"
	"legalai.local/legalai/services/core/internal/skills"
)

// Most is how many a person may keep. All of them go into every answer.
const Most = 10

type Preference struct {
	ID   uuid.UUID
	Text string
}

// List gives this person's own, oldest first. The row rules hide everybody else's.
func List(ctx context.Context, tx pgx.Tx) ([]Preference, error) {
	rows, err := tx.Query(ctx, `SELECT id, text FROM core.preferences ORDER BY created_at, id LIMIT $1`, Most)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Preference])
}

// Server is for the services that write answers, as the person asking.
type Server struct {
	pb.UnimplementedPreferenceServiceServer
	DB *firmdb.DB
}

func (s *Server) ListPreferences(ctx context.Context, _ *pb.ListPreferencesRequest) (*pb.ListPreferencesResponse, error) {
	out := &pb.ListPreferencesResponse{}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		all, err := List(ctx, tx)
		for _, p := range all {
			out.Texts = append(out.Texts, p.Text)
		}
		if err != nil {
			return err
		}
		rules, err := reviewrules.List(ctx, tx)
		for _, rule := range rules {
			out.ReviewRules = append(out.ReviewRules, rule.Text)
		}
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "preferences", err)
	}
	return out, nil
}

// ReadSkill hands over a skill to someone who may run it.
func (s *Server) ReadSkill(ctx context.Context, in *pb.ReadSkillRequest) (*pb.ReadSkillResponse, error) {
	id, err := uuid.Parse(in.Id)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, "send the ID of a skill")
	}
	out := &pb.ReadSkillResponse{}
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		k, err := skills.Read(ctx, tx, id)
		out.Name, out.Text, out.Format = k.Name, k.Text, k.Format
		return err
	}); err != nil {
		return nil, rpcerr.Status(ctx, "preferences", err)
	}
	return out, nil
}
