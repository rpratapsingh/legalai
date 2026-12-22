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

func (s *server) ListIssues(ctx context.Context, r ListIssuesRequestObject) (ListIssuesResponseObject, error) {
	out := IssueList{Issues: []Issue{}}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		if err := visible(ctx, tx, r.ProjectId); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, kind, serious, title, sources, found_by, review FROM agents.issues WHERE project_id=$1
			ORDER BY CASE serious WHEN 'high' THEN 0 WHEN 'medium' THEN 1 ELSE 2 END, kind, created_at, id LIMIT 500`, r.ProjectId)
		if err != nil {
			return err
		}
		if out.Issues, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (x Issue, err error) {
			var raw []byte
			if err := row.Scan(&x.Id, &x.Kind, &x.Serious, &x.Title, &raw, &x.FoundBy, &x.Review); err != nil {
				return x, err
			}
			return x, json.Unmarshal(raw, &x.Sources)
		}); err != nil {
			return err
		}
		var run IssueRun
		err = tx.QueryRow(ctx, `SELECT r.id, CASE WHEN late THEN 'failed' ELSE r.status END, CASE WHEN late THEN 'This did not start. Start it again.' ELSE r.problem END, r.left_out, r.created_at,
			(SELECT count(*) FROM agents.issue_files f WHERE f.run_id=r.id), (SELECT count(*) FROM agents.issue_files f WHERE f.run_id=r.id AND f.status IN ('done','failed')),
			ARRAY(SELECT f.name FROM agents.issue_files f WHERE f.run_id=r.id AND f.status='failed' ORDER BY f.position)
			FROM (SELECT *, status='working' AND created_at < now()-interval '15 minutes' AND NOT EXISTS (SELECT 1 FROM agents.issue_files f WHERE f.run_id=issue_runs.id) AS late FROM agents.issue_runs) r
			WHERE r.project_id=$1 ORDER BY r.created_at DESC LIMIT 1`, r.ProjectId).Scan(&run.Id, &run.Status, &run.Problem, &run.LeftOut, &run.CreatedAt, &run.Files, &run.FilesDone, &run.NotRead)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out.Run = &run
		return err
	})
	return ListIssues200JSONResponse(out), err
}

func (s *server) FindIssues(ctx context.Context, r FindIssuesRequestObject) (FindIssuesResponseObject, error) {
	if r.Body.Id == uuid.Nil {
		return nil, errInvalid
	}
	who, busy := authz.From(ctx), false
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.issue_runs WHERE project_id=$1 AND status='working' AND id<>$2 AND created_at > now()-interval '15 minutes') WHERE core.can_edit($1)`, r.ProjectId, r.Body.Id).Scan(&busy)
	}); err != nil {
		return nil, err
	}
	if busy {
		return nil, errInvalid
	}
	if _, err := s.Core.StartWork(authz.Pass(ctx, who), &corepb.StartWorkRequest{WorkId: r.Body.Id.String(), ProjectId: r.ProjectId.String(), Kind: "problems"}); err != nil {
		return nil, err
	}
	if err := s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO agents.issue_runs (id,firm_id,project_id,started_by,recipe_version) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, r.Body.Id, who.FirmID(), r.ProjectId, who.UserID(), s.Issues.Version)
		return err
	}); err != nil {
		return nil, err
	}
	return FindIssues202Response{}, s.Jobs.FindIssues(ctx, r.Body.Id, s.Issues.Limits.Parallel)
}

func (s *server) StopIssues(ctx context.Context, r StopIssuesRequestObject) (StopIssuesResponseObject, error) {
	if err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var one int
		return tx.QueryRow(ctx, `SELECT 1 FROM agents.issue_runs WHERE id=$1 AND core.can_edit(project_id)`, r.RunId).Scan(&one)
	}); err != nil {
		return nil, err
	}
	return StopIssues202Response{}, s.Jobs.StopIssues(ctx, r.RunId)
}

func (s *server) ReviewIssue(ctx context.Context, r ReviewIssueRequestObject) (ReviewIssueResponseObject, error) {
	to := r.Body.Review
	if to != "open" && to != "accepted" && to != "dismissed" {
		return nil, errInvalid
	}
	who := authz.From(ctx)
	return ReviewIssue204Response{}, s.DB.Write(ctx, who, func(tx pgx.Tx) error {
		var project uuid.UUID
		if err := tx.QueryRow(ctx, `UPDATE agents.issues SET review=$2, reviewed_by=CASE WHEN $2='open' THEN NULL ELSE $3::uuid END, reviewed_at=CASE WHEN $2='open' THEN NULL ELSE now() END WHERE id=$1 RETURNING project_id`, r.ItemId, to, who.UserID()).Scan(&project); err != nil {
			return err
		}
		return decided(ctx, tx, project, "problem", r.ItemId, again(string(to)), nil)
	})
}

var (
	issueKinds   = map[IssueKind]string{"risk": "Risk", "missing_paper": "Paper not among the files", "contradiction": "Contradiction"}
	issueLevels  = map[IssueSerious]string{"high": "High", "medium": "Medium", "low": "Low"}
	issueReviews = map[IssueReview]string{"open": "Not reviewed", "accepted": "Accepted by a lawyer"}
)

// issueGrid lists problems for an export, and how many a lawyer dismissed.
func issueGrid(all []Issue) (g office.Grid, left int) {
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
		}
		g.Rows = append(g.Rows, []office.Cell{office.Text(x.Title), office.Text(issueKinds[x.Kind]), office.Text(issueLevels[x.Serious]), office.Text(where), office.Text(issueReviews[x.Review])})
	}
	return g, left
}
