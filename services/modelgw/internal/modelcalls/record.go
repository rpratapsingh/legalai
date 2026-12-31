package modelcalls

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Beginner is a pool or a connection.
type Beginner interface {
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Record is what a call's record starts with: what goes to the model.
type Record struct {
	ID, Firm, Matter, Person        uuid.UUID
	Second                          uuid.UUID // the other matter the question reads, or the zero ID
	Kind, Work, Reference, Job      string
	Provider, Model                 string
	Settings, Tools, Turns, Sources []byte // JSON; Sources is a list of {id, text, passageId}
	Instructions, Schema, PromptSHA string
	Passages                        []string
}

// Result is what the record is finished with: what came back.
type Result struct {
	Model, Reply              string // an empty Model keeps the one asked for
	Calls                     []byte // JSON
	Input, Output, Cached, Ms int64
	CacheWritten              int64 // part of Input, which costs more
	Attempts                  int
	Outcome                   string
}

// The gateway writes records with no one signed in, so it writes as
// modelgw_record, a role that logs in as no one and that the gateway becomes for
// one transaction. It may add a record and its sources, and finish a record that
// is still running, and nothing else. The database adds sources only to a record
// started in the same transaction (modelgw.keep_record).
func asRecorder(ctx context.Context, db Beginner, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL ROLE modelgw_record`); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Begin starts a record, sources included, before the model is asked.
func Begin(ctx context.Context, db Beginner, r Record) error {
	return asRecorder(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO modelgw.model_calls (id, firm_id, matter_id, person_id, kind, work, reference, job, provider, model,
			settings, instructions, tools, json_schema, turns, passages, prompt_sha256, second_matter_id) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,nullif($18, '00000000-0000-0000-0000-000000000000'::uuid))`,
			r.ID, r.Firm, r.Matter, r.Person, r.Kind, r.Work, r.Reference, r.Job, r.Provider, r.Model,
			r.Settings, r.Instructions, r.Tools, r.Schema, r.Turns, r.Passages, r.PromptSHA, r.Second); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO modelgw.model_call_sources (call_id, ordinal, firm_id, matter_id, label, passage_id, text)
			SELECT $1, n, $2, $3, s->>'id', nullif(s->>'passageId', ''), coalesce(s->>'text', '') FROM jsonb_array_elements($4::jsonb) WITH ORDINALITY x(s, n)`,
			r.ID, r.Firm, r.Matter, r.Sources)
		return err
	})
}

// End finishes a record that is still running. A finished record stays as it is.
func End(ctx context.Context, db Beginner, id uuid.UUID, r Result) error {
	return asRecorder(ctx, db, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE modelgw.model_calls SET model = coalesce(nullif($2, ''), model), reply = $3, reply_calls = $4, input_tokens = $5,
			output_tokens = $6, cached_tokens = $7, ms = $8, attempts = $9, outcome = $10, cache_write_tokens = $11 WHERE id = $1 AND outcome = 'running'`,
			id, r.Model, r.Reply, r.Calls, r.Input, r.Output, r.Cached, r.Ms, r.Attempts, r.Outcome, r.CacheWritten)
		return err
	})
}
