package api

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/figures"
)

// The admin's Technical page. The view it reads has no column that holds a word of a
// question or an answer, and answers nobody but an admin.

func (s *server) forAdmin(ctx context.Context, fn func(pgx.Tx) error) error {
	return s.threads.DB.Write(ctx, authz.From(ctx), func(tx pgx.Tx) error {
		var yes bool
		if err := tx.QueryRow(ctx, `SELECT core.am_admin()`).Scan(&yes); err != nil {
			return err
		}
		if !yes {
			return pgx.ErrNoRows
		}
		return fn(tx)
	})
}

func (s *server) ListTechnicalQuestions(ctx context.Context, r ListTechnicalQuestionsRequestObject) (ListTechnicalQuestionsResponseObject, error) {
	out := TechnicalQuestions{Questions: []TechnicalQuestion{}}
	err := s.forAdmin(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, at, finished_at, state, who, matter, client, restricted, removed, retried FROM research.admin_questions
			WHERE ($1::text IS NULL OR state = $1) AND ($2::uuid IS NULL OR (at, id) < (SELECT l.at, l.id FROM research.admin_questions l WHERE l.id = $2))
			ORDER BY at DESC, id DESC LIMIT $3`, r.Params.State, r.Params.Before, figures.Page+1)
		if err != nil {
			return err
		}
		out.Questions, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (q TechnicalQuestion, err error) {
			return q, row.Scan(&q.Id, &q.At, &q.FinishedAt, &q.State, &q.Person, &q.Matter, &q.Client, &q.Restricted, &q.Removed, &q.Retried)
		})
		return err
	})
	if err != nil {
		return nil, err
	}
	if out.More = len(out.Questions) > figures.Page; out.More {
		out.Questions = out.Questions[:figures.Page]
	}
	name := func(id uuid.UUID) string { return "question:" + id.String() }
	works := make([]string, len(out.Questions))
	for i, q := range out.Questions {
		works[i] = name(q.Id)
	}
	stages, ok := figures.Of(ctx, s.records, works)
	out.Figures = ok
	for i := range out.Questions {
		out.Questions[i].Stages = []WorkStage{}
		for _, g := range stages[name(out.Questions[i].Id)] {
			out.Questions[i].Stages = append(out.Questions[i].Stages, WorkStage{Job: g.Job, Provider: g.Provider, Model: g.Model, Calls: g.Calls, Failed: g.Failed, Repeats: g.Repeats,
				InputTokens: g.InputTokens, OutputTokens: g.OutputTokens, CachedTokens: g.CachedTokens, Ms: g.Ms, Dollars: g.Dollars, Unpriced: g.Unpriced})
		}
	}
	return ListTechnicalQuestions200JSONResponse(out), nil
}

func (s *server) ListTechnicalModels(ctx context.Context, _ ListTechnicalModelsRequestObject) (ListTechnicalModelsResponseObject, error) {
	got, err := s.records.ListRoutes(authz.Pass(ctx, authz.From(ctx)), &mpb.ListRoutesRequest{})
	if err != nil {
		return nil, hidden(err)
	}
	out := TechnicalModels{Profile: got.Profile, Models: []TechnicalModel{}}
	for _, m := range got.Routes {
		out.Models = append(out.Models, TechnicalModel{Job: m.Job, Provider: m.Provider, Model: m.Model, Fallback: m.Fallback, ContextTokens: m.ContextTokens, MaxOutputTokens: m.MaxOutputTokens})
	}
	return ListTechnicalModels200JSONResponse(out), nil
}
