package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/figures"
	"legalai.local/legalai/services/agents/internal/tasks"
)

// ListTechnicalTasks is for the admin's Technical page. The views it reads have no
// column that holds a word of a request, a step or an answer, and answer nobody but
// an admin.
func (s *server) ListTechnicalTasks(ctx context.Context, r ListTechnicalTasksRequestObject) (ListTechnicalTasksResponseObject, error) {
	out := TechnicalTasks{Tasks: []TechnicalTask{}}
	used := map[uuid.UUID][]ToolUse{}
	err := s.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var yes bool
		if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&yes); err != nil {
			return err
		}
		if !yes {
			return errGone
		}
		rows, err := tx.Query(ctx, `SELECT id, at, finished_at, state, who, matter, client, restricted, extract(epoch FROM waited)::bigint, turns, removed FROM agents.admin_tasks
			WHERE ($1::text IS NULL OR state = $1) AND ($2::uuid IS NULL OR (at, id) < (SELECT l.at, l.id FROM agents.admin_tasks l WHERE l.id = $2))
			ORDER BY at DESC, id DESC LIMIT $3`, r.Params.State, r.Params.Before, figures.Page+1)
		if err != nil {
			return err
		}
		out.Tasks, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (t TechnicalTask, err error) {
			return t, row.Scan(&t.Id, &t.At, &t.FinishedAt, &t.State, &t.Person, &t.Matter, &t.Client, &t.Restricted, &t.WaitedSeconds, &t.Turns, &t.Removed)
		})
		if err != nil {
			return err
		}
		if out.More = len(out.Tasks) > figures.Page; out.More {
			out.Tasks = out.Tasks[:figures.Page]
		}
		ids := make([]uuid.UUID, len(out.Tasks))
		for i, t := range out.Tasks {
			ids[i] = t.Id
		}
		repaired := map[uuid.UUID]int{}
		if rows, err = tx.Query(ctx, `SELECT task_id, repaired FROM agents.admin_task_repairs WHERE task_id = ANY ($1)`, ids); err != nil {
			return err
		}
		var task uuid.UUID
		var points int
		if _, err = pgx.ForEachRow(rows, []any{&task, &points}, func() error { repaired[task] = points; return nil }); err != nil {
			return err
		}
		for i := range out.Tasks {
			out.Tasks[i].Repaired = repaired[out.Tasks[i].Id]
		}
		// A tool that does not exist has a name the model made up, which could hold a word of the matter.
		rows, err = tx.Query(ctx, `SELECT task_id, CASE WHEN tool = ANY ($2) THEN tool ELSE 'unknown' END, sum(calls)::bigint, sum(failed)::bigint
			FROM agents.admin_task_tools WHERE task_id = ANY ($1) GROUP BY 1, 2 ORDER BY 1, 3 DESC, 2`, ids, tasks.ToolNames())
		if err != nil {
			return err
		}
		var use ToolUse
		_, err = pgx.ForEachRow(rows, []any{&task, &use.Tool, &use.Calls, &use.Failed}, func() error {
			used[task] = append(used[task], use)
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	name := func(id uuid.UUID) string { return "task:" + id.String() }
	works := make([]string, len(out.Tasks))
	for i, t := range out.Tasks {
		works[i] = name(t.Id)
	}
	stages, ok := figures.Of(ctx, s.Records, works)
	out.Figures = ok
	for i := range out.Tasks {
		t := &out.Tasks[i]
		t.Tools, t.Stages = append([]ToolUse{}, used[t.Id]...), []WorkStage{}
		for _, g := range stages[name(t.Id)] {
			t.Stages = append(t.Stages, WorkStage{Job: g.Job, Provider: g.Provider, Model: g.Model, Calls: g.Calls, Failed: g.Failed, Repeats: g.Repeats,
				InputTokens: g.InputTokens, OutputTokens: g.OutputTokens, CachedTokens: g.CachedTokens, Ms: g.Ms, Dollars: g.Dollars, Unpriced: g.Unpriced})
		}
	}
	return ListTechnicalTasks200JSONResponse(out), nil
}
