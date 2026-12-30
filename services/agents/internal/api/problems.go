package api

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/office"
)

func (s *server) ListProblems(ctx context.Context, r ListProblemsRequestObject) (ListProblemsResponseObject, error) {
	out := ProblemList{Problems: []Problem{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.MatterId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, kind, serious, title, sources, found_by, review, nullif(settled, ''), right_source, nullif(answered_by IS NOT NULL, false) FROM agents.problems WHERE matter_id=$1
			ORDER BY CASE serious WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END, kind, created_at, id LIMIT 500`, r.MatterId)
		if err != nil {
			return err
		}
		if out.Problems, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Problem, err error) {
			var raw []byte
			if err := row.Scan(&x.Id, &x.Kind, &x.Serious, &x.Title, &raw, &x.FoundBy, &x.Review, &x.Settled, &x.RightSource, &x.Answered); err != nil {
				return x, err
			}
			return x, json.Unmarshal(raw, &x.Sources)
		}); err != nil {
			return err
		}
		var run ProblemRun
		err = tx.QueryRow(ctx, `SELECT r.id, CASE WHEN late THEN 'failed' ELSE r.status END, CASE WHEN late THEN 'This did not start. Start it again.' ELSE r.problem END, r.left_out, r.created_at,
			(SELECT count(*) FROM agents.problem_files f WHERE f.run_id=r.id), (SELECT count(*) FROM agents.problem_files f WHERE f.run_id=r.id AND f.status IN ('done','failed')),
			ARRAY(SELECT f.name FROM agents.problem_files f WHERE f.run_id=r.id AND f.status='failed' ORDER BY f.position)
			FROM (SELECT *, status='working' AND created_at < now()-interval '15 minutes' AND NOT EXISTS (SELECT 1 FROM agents.problem_files f WHERE f.run_id=problem_runs.id) AS late FROM agents.problem_runs) r
			WHERE r.matter_id=$1 ORDER BY r.created_at DESC LIMIT 1`, r.MatterId).Scan(&run.Id, &run.Status, &run.Problem, &run.LeftOut, &run.CreatedAt, &run.Files, &run.FilesDone, &run.NotRead)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out.Run = &run
		return err
	})
	return ListProblems200JSONResponse(out), err
}

func (s *server) FindProblems(ctx context.Context, r FindProblemsRequestObject) (FindProblemsResponseObject, error) {
	if r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who, busy := authz.From(ctx), false
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.problem_runs WHERE matter_id=$1 AND status='working' AND id<>$2 AND created_at > now()-interval '15 minutes') WHERE core.can_edit($1)`, r.MatterId, r.Body.Id).Scan(&busy)
	}); err != nil {
		return nil, err
	}
	if busy {
		return nil, errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), MatterId: r.MatterId.String(), Kind: "problems"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.problem_runs (id,firm_id,matter_id,started_by,recipe_version) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, r.Body.Id, who.FirmID(), r.MatterId, who.PersonID(), s.Problems.Version)
		return err
	}); err != nil {
		return nil, err
	}
	return FindProblems202Response{}, s.Jobs.FindProblems(ctx, r.Body.Id, s.Problems.Limits.Parallel)
}

func (s *server) StopProblems(ctx context.Context, r StopProblemsRequestObject) (StopProblemsResponseObject, error) {
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM agents.problem_runs WHERE id=$1 AND core.can_edit(matter_id)`, r.RunId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return StopProblems202Response{}, s.Jobs.StopProblems(ctx, r.RunId)
}

func (s *server) ReviewProblem(ctx context.Context, r ReviewProblemRequestObject) (ReviewProblemResponseObject, error) {
	to := r.Body.Review
	if to != "open" && to != "accepted" && to != "dismissed" {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return ReviewProblem204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE agents.problems SET review=$2, settled='', right_source=NULL, answered_by=CASE WHEN $2='accepted' THEN answered_by END, reviewed_by=CASE WHEN $2='open' THEN NULL ELSE $3::uuid END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1 RETURNING matter_id`, r.ItemId, to, who.PersonID()).Scan(&matter); err != nil {
			return err
		}
		return s.decided(ctx, matter, "problem", r.ItemId, again(string(to)), nil)
	})
}

// SettleProblem says how papers that disagree are to be read. When one is right
// they do disagree, so the finding is accepted; when both are, it is dismissed.
func (s *server) SettleProblem(ctx context.Context, r SettleProblemRequestObject) (SettleProblemResponseObject, error) {
	settled, source := r.Body.Settled, r.Body.Source
	how, ok := map[SettleProblemJSONBodySettled]struct{ review, settled, log string }{
		"open": {"open", "", "reopened"}, "one": {"accepted", "one", "one_right"}, "both": {"dismissed", "both", "both_right"}}[settled]
	if !ok || (settled == "one") != (source != nil) || source != nil && *source < 0 {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return SettleProblem204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var matter uuid.UUID
		var sources int
		if err := tx.QueryRow(ctx, `SELECT matter_id, jsonb_array_length(sources) FROM agents.problems WHERE id=$1 AND kind='contradiction' AND core.can_edit(matter_id) FOR UPDATE`, r.ItemId).Scan(&matter, &sources); err != nil {
			return err
		}
		if source != nil && *source >= sources {
			return errInvalid
		}
		if _, err := tx.Exec(ctx, `UPDATE agents.problems SET review=$2, settled=$3, right_source=$4, reviewed_by=CASE WHEN $2='open' THEN NULL ELSE $5::uuid END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1`,
			r.ItemId, how.review, how.settled, source, who.PersonID()); err != nil {
			return err
		}
		return s.decided(ctx, matter, "problem", r.ItemId, how.log, nil)
	})
}

var (
	problemKinds   = map[ProblemKind]string{"risk": "Risk", "missing_paper": "Paper not among the files", "contradiction": "Contradiction"}
	problemLevels  = map[ProblemSerious]string{"high": "High", "medium": "Medium", "low": "Low"}
	problemReviews = map[ProblemReview]string{"open": "Not reviewed", "accepted": "Accepted by a lawyer"}
)

// problemGrid lists problems for an export, and how many a lawyer dismissed.
func problemGrid(all []Problem) (g office.Grid, left int) {
	g = office.Grid{Name: "Problems", Head: []string{"Problem", "Kind", "How serious", "Where it says so", "Review"}, Widths: []int{50, 22, 14, 70, 24}}
	for _, x := range all {
		if x.Review == "dismissed" {
			left++
			continue
		}
		where := ""
		for i, p := range x.Sources {
			if i > 0 {
				where += "\n"
			}
			where += "“" + p.Quote + "” (" + p.Title + ", page " + itoa(p.Page) + ")"
			if x.RightSource != nil && *x.RightSource == i {
				where += ", right according to a lawyer"
			}
		}
		if x.FoundBy == "lawyer" {
			where = "Added by a lawyer"
		}
		review := problemReviews[x.Review]
		if x.Answered != nil {
			review = "A file was given for it"
		}
		g.Rows = append(g.Rows, []office.Cell{office.Text(x.Title), office.Text(problemKinds[x.Kind]), office.Text(problemLevels[x.Serious]), office.Text(where), office.Text(review)})
	}
	return g, left
}
