package runs

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/dates"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
)

var namespace = uuid.MustParse("6a2f7f0e-3b0c-4a57-9c0e-0d8f5f1f4e21")

// Notes are codes in Temporal and plain words only in our own database.
var notes = map[string]string{
	"":           "",
	"not_sorted": "The dates were found but could not all be sorted.",
	"limit":      "The limit for this task was reached. The remaining dates are listed but not sorted.",
}

type Activities struct {
	DB      *firmdb.DB
	Work    corepb.WorkServiceClient
	Matters corepb.MatterServiceClient
	Files   spb.SearchServiceClient
	Models  mpb.ModelGatewayServiceClient
	Recipes map[string]recipes.Recipe
	Public  ed25519.PublicKey
}

var plain = job.Plain

func (a *Activities) base() job.Base { return job.Base{DB: a.DB, Work: a.Work, Public: a.Public} }

func (a *Activities) open(ctx context.Context, run string) (authz.AccessScope, uuid.UUID, error) {
	return a.base().Open(ctx, run)
}

func (a *Activities) save(ctx context.Context, who authz.AccessScope, what string, do func(pgx.Tx) error) error {
	return a.base().Save(ctx, who, what, do)
}

func (a *Activities) Plan(ctx context.Context, run string) (Plan, error) {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.open(ctx, run)
	if err != nil {
		return Plan{}, err
	}
	found, err := a.Matters.ListReadyFiles(authz.Pass(ctx, who), &corepb.ListReadyFilesRequest{MatterId: matter.String()})
	if err != nil {
		return Plan{}, plain("listing the documents", err)
	}
	var name string
	var ask bool
	if err := a.save(ctx, who, "reading the task", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT recipe, ask_first FROM agents.chronology_runs WHERE id=$1`, run).Scan(&name, &ask)
	}); err != nil {
		return Plan{}, err
	}
	recipe, ok := a.Recipes[name]
	problem := ""
	switch {
	case !ok:
		problem = "This kind of task is no longer available."
	case len(found.Files) == 0:
		problem = "There are no files ready to read yet."
	case len(found.Files) > recipe.Limits.Files:
		problem = fmt.Sprintf("This matter has %d files. One task can read up to %d.", len(found.Files), recipe.Limits.Files)
	}
	if problem != "" {
		if err := a.save(ctx, who, "saving the plan", func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `UPDATE agents.chronology_runs SET status='failed', problem=$2, finished_at=now() WHERE id=$1`, run, problem)
			return err
		}); err != nil {
			return Plan{}, err
		}
		_, err := a.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
		if err != nil {
			return Plan{}, plain("ending the task", err)
		}
		return Plan{}, temporal.NewNonRetryableApplicationError("refused", refused, nil)
	}
	pages := 0
	for _, d := range found.Files {
		pages += int(d.Pages)
	}
	plan := Plan{Ask: ask || pages > recipe.Limits.AskAbovePages, Parallel: recipe.Limits.Parallel}
	next := "working"
	if plan.Ask {
		next = "waiting"
	}
	err = a.save(ctx, who, "saving the plan", func(tx pgx.Tx) error {
		for i, d := range found.Files {
			id := uuid.NewSHA1(namespace, []byte(run+"|"+d.Id))
			plan.Parts = append(plan.Parts, id.String())
			if _, err := tx.Exec(ctx, `INSERT INTO agents.parts (id,firm_id,matter_id,run_id,position,file_id,file_name,pages) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (id) DO NOTHING`,
				id, who.FirmID(), matter, run, i, d.Id, d.Name, d.Pages); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE agents.chronology_runs SET status=$2, files=$3, pages=$4 WHERE id=$1 AND status='planning'`, run, next, len(found.Files), pages)
		return err
	})
	return plan, err
}

func (a *Activities) Working(ctx context.Context, run string) error {
	who, _, err := a.open(ctx, run)
	if err != nil {
		return err
	}
	return a.save(ctx, who, "starting the task", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.chronology_runs SET status='working' WHERE id=$1 AND status='waiting'`, run)
		return err
	})
}

type part struct {
	matter, document uuid.UUID
	recipe           string
	who              authz.AccessScope
}

func (a *Activities) openPart(ctx context.Context, run, id string) (p part, err error) {
	if p.who, p.matter, err = a.open(ctx, run); err != nil {
		return p, err
	}
	return p, a.save(ctx, p.who, "opening the part", func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT p.file_id, r.recipe FROM agents.parts p JOIN agents.chronology_runs r ON r.id=p.run_id WHERE p.id=$1 AND r.id=$2`, id, run).Scan(&p.document, &p.recipe)
	})
}

func (a *Activities) mark(ctx context.Context, p part, id, state string) error {
	return a.save(ctx, p.who, "saving progress", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.parts SET status=$2 WHERE id=$1 AND status IN ('waiting','reading','sorting')`, id, state)
		return err
	})
}

// FindDates reads one document in order. No model is involved, so nothing can be
// invented or skipped, and a repeat finds the same dates with the same IDs.
func (a *Activities) FindDates(ctx context.Context, run, id string) error {
	defer temporalx.KeepAlive(ctx)()
	piece, err := a.openPart(ctx, run, id)
	if err != nil {
		return err
	}
	if err := a.mark(ctx, piece, id, "reading"); err != nil {
		return err
	}
	const page = 100
	for from := int32(0); ; {
		if from > 0 { // a new identity each time: it lasts one minute
			if piece.who, _, err = a.open(ctx, run); err != nil {
				return err
			}
		}
		listed, err := a.Files.ListPassages(authz.Pass(ctx, piece.who), &spb.ListPassagesRequest{FileId: piece.document.String(), FromOrdinal: from, Limit: page})
		if err != nil {
			return plain("reading the document", err)
		}
		batch := &pgx.Batch{}
		for _, t := range listed.Passages {
			english, hindi := 0, 0
			for _, d := range dates.Find(t.Text) {
				// Hindi dates have numbers of their own, so a date found before we
				// read Hindi keeps its ID, and with it the lawyer's review.
				id, position := fmt.Sprintf("%s|%d|%s", t.Id, english, d.Written), int(t.Ordinal)*1000+english
				if d.Hindi() {
					id, position = fmt.Sprintf("%s|hindi|%d|%s", t.Id, hindi, d.Written), int(t.Ordinal)*1000+500+hindi
					hindi++
				} else {
					english++
				}
				batch.Queue(`INSERT INTO agents.dates (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,day,no_year,written,sentence)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12) ON CONFLICT (id) DO NOTHING`,
					uuid.NewSHA1(namespace, []byte(id)), piece.who.FirmID(), piece.matter, piece.document, t.FileName, t.Id, t.Page, position, d.Day, d.NoYear, d.Written, d.Sentence)
			}
			for i, l := range dates.FindLimits(t.Text) {
				var ends *time.Time
				if l.Start != nil {
					if end, ok := l.End(*l.Start); ok {
						ends = &end
					}
				}
				batch.Queue(`INSERT INTO agents.time_limits (id,firm_id,matter_id,file_id,file_name,passage_id,page,position,written,sentence,amount,unit,backwards,cannot,start_day,start_written,ends)
					VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17) ON CONFLICT (id) DO NOTHING`,
					uuid.NewSHA1(namespace, fmt.Appendf(nil, "%s|limit|%d|%s", t.Id, i, l.Written)), piece.who.FirmID(), piece.matter, piece.document, t.FileName, t.Id, t.Page, int(t.Ordinal)*1000+i,
					l.Written, l.Sentence, l.Count, l.Unit, l.Before, l.Cannot, l.Start, l.StartWritten, ends)
			}
		}
		if batch.Len() > 0 {
			if err := a.save(ctx, piece.who, "saving dates", func(tx pgx.Tx) error { return tx.SendBatch(ctx, batch).Close() }); err != nil {
				return err
			}
		}
		if len(listed.Passages) < page {
			break
		}
		from = listed.Passages[len(listed.Passages)-1].Ordinal + 1
	}
	return a.save(ctx, piece.who, "counting dates", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.parts SET dates=(SELECT count(*) FROM agents.dates WHERE file_id=$2) WHERE id=$1`, id, piece.document)
		return err
	})
}

const rules = "You help lawyers in India sort what is in their case files. Answer only with the requested form."

const schema = `{"type":"object","properties":{"dates":{"type":"array","items":{"type":"object","properties":{"id":{"type":"string"},"kind":{"type":"string","enum":["event","deadline","reference"]}},"required":["id","kind"]}}},"required":["dates"]}`

// SortDates asks the model what kind each date is. It can only choose between
// three words, so it cannot change a date or add one. It returns a note code.
func (a *Activities) SortDates(ctx context.Context, run, id string) (string, error) {
	defer temporalx.KeepAlive(ctx)()
	piece, err := a.openPart(ctx, run, id)
	if err != nil {
		return "", err
	}
	if err := a.mark(ctx, piece, id, "sorting"); err != nil {
		return "", err
	}
	recipe, ok := a.Recipes[piece.recipe]
	if !ok {
		return "not_sorted", nil
	}
	type row struct {
		ID                         uuid.UUID
		Position                   int
		Written, Sentence, Passage string
	}
	note := ""
	for after, first := -1, true; ; first = false {
		if !first {
			if piece.who, _, err = a.open(ctx, run); err != nil {
				return "", err
			}
		}
		var rows []row
		allowed := true
		if err := a.save(ctx, piece.who, "reading dates", func(tx pgx.Tx) error {
			q, err := tx.Query(ctx, `SELECT id, position, written, sentence, coalesce(passage_id::text, '') FROM agents.dates WHERE file_id=$1 AND kind='unsorted' AND position>$2 ORDER BY position LIMIT $3`, piece.document, after, recipe.Limits.Batch)
			if err != nil {
				return err
			}
			if rows, err = pgx.CollectRows(q, pgx.RowToStructByPos[row]); err != nil || len(rows) == 0 {
				return err
			}
			// The count is taken before the call, so retries are counted too.
			done, err := tx.Exec(ctx, `UPDATE agents.chronology_runs SET model_calls=model_calls+1 WHERE id=$1 AND model_calls<$2`, run, recipe.Limits.ModelCalls)
			allowed = done.RowsAffected() == 1
			return err
		}); err != nil {
			return "", err
		}
		if len(rows) == 0 {
			return note, nil
		}
		if !allowed {
			return "limit", nil
		}
		after = rows[len(rows)-1].Position
		in := &mpb.GenerateRequest{Job: recipe.Job, Rules: rules, Recipe: recipe.Rules, JsonSchema: schema, Turns: []*mpb.Turn{{Role: mpb.Turn_ROLE_USER, Text: "Sort every source."}}}
		for i, r := range rows {
			in.Sources = append(in.Sources, &mpb.Source{Id: fmt.Sprintf("D%d", i+1), Text: "Date: " + r.Written + "\nSentence: " + r.Sentence, PassageId: r.Passage})
		}
		kinds, err := a.sort(ctx, in)
		if err != nil {
			return "", err
		}
		if err := a.save(ctx, piece.who, "saving kinds", func(tx pgx.Tx) error {
			b := &pgx.Batch{}
			for i, r := range rows {
				k := kinds[fmt.Sprintf("D%d", i+1)]
				if !slices.Contains([]string{"event", "deadline", "reference"}, k) {
					note = "not_sorted"
					continue
				}
				b.Queue(`UPDATE agents.dates SET kind=$2 WHERE id=$1 AND kind='unsorted'`, r.ID, k)
			}
			return tx.SendBatch(ctx, b).Close()
		}); err != nil {
			return "", err
		}
	}
}

// sort makes one model call. A reply that is not in the right form sorts nothing.
func (a *Activities) sort(ctx context.Context, in *mpb.GenerateRequest) (map[string]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	stream, err := a.Models.Generate(ctx, in)
	if err != nil {
		return nil, plain("the model call", err)
	}
	var text strings.Builder
	for {
		r, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, plain("the model call", err)
		}
		text.WriteString(r.GetDelta())
	}
	var reply struct {
		Dates []struct{ ID, Kind string } `json:"dates"`
	}
	out := map[string]string{}
	if json.Unmarshal([]byte(text.String()), &reply) == nil {
		for _, d := range reply.Dates {
			if _, twice := out[d.ID]; !twice {
				out[d.ID] = d.Kind
			}
		}
	}
	return out, nil
}

func (a *Activities) ClosePart(ctx context.Context, run, id, state, note string) error {
	p, err := a.openPart(ctx, run, id)
	if err != nil {
		return err
	}
	words := notes[note]
	if state == "failed" {
		words = "This document could not be read."
	}
	return a.save(ctx, p.who, "closing the part", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.parts SET status=$2, note=$3 WHERE id=$1`, id, state, words)
		return err
	})
}

// Finish records how the run ended and lists what a lawyer should look at.
func (a *Activities) Finish(ctx context.Context, run, state string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.save(ctx, who, "finishing the task", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.parts SET status='stopped' WHERE run_id=$1 AND status IN ('waiting','reading','sorting')`, run); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT d.id, d.kind='deadline', d.no_year FROM agents.dates d JOIN agents.parts p ON p.file_id=d.file_id
			WHERE p.run_id=$1 AND d.review<>'dismissed' AND (d.kind='deadline' OR d.no_year AND d.kind<>'reference')`, run)
		if err != nil {
			return err
		}
		type flag struct {
			ID               uuid.UUID
			Deadline, NoYear bool
		}
		flags, err := pgx.CollectRows(rows, pgx.RowToStructByPos[flag])
		if err != nil {
			return err
		}
		b := &pgx.Batch{}
		for _, f := range flags {
			for kind, yes := range map[string]bool{"possible_deadline": f.Deadline, "year_missing": f.NoYear} {
				if yes {
					b.Queue(`INSERT INTO agents.date_checks (id,firm_id,matter_id,date_id,kind) VALUES ($1,$2,$3,$4,$5) ON CONFLICT (id) DO NOTHING`, uuid.NewSHA1(namespace, []byte(f.ID.String()+kind)), who.FirmID(), matter, f.ID, kind)
				}
			}
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return err
		}
		// Every time limit may be a deadline, so each one is shown without asking the model.
		if rows, err = tx.Query(ctx, `SELECT l.id FROM agents.time_limits l JOIN agents.parts p ON p.file_id=l.file_id WHERE p.run_id=$1 AND l.review<>'dismissed'`, run); err != nil {
			return err
		}
		limits, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		b = &pgx.Batch{}
		for _, id := range limits {
			b.Queue(`INSERT INTO agents.date_checks (id,firm_id,matter_id,time_limit_id,kind) VALUES ($1,$2,$3,$4,'time_limit') ON CONFLICT (id) DO NOTHING`, uuid.NewSHA1(namespace, []byte(id.String()+"time_limit")), who.FirmID(), matter, id)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `UPDATE agents.chronology_runs SET finished_at=now(), status=CASE WHEN $2='finished' AND NOT EXISTS (SELECT 1 FROM agents.parts WHERE run_id=$1 AND status<>'failed') THEN 'failed' ELSE $2 END,
			problem=CASE WHEN $2='failed' THEN 'Something went wrong. Start the task again.' WHEN $2='finished' AND NOT EXISTS (SELECT 1 FROM agents.parts WHERE run_id=$1 AND status<>'failed') THEN 'None of the files could be read.' ELSE problem END
			WHERE id=$1 AND status IN ('planning','waiting','working')`, run, state)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
	return plain("ending the task", err)
}

// Abandon is for a run nobody may continue.
func (a *Activities) Abandon(ctx context.Context, run string) error {
	return plain("stopping the task", a.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return job.Stop(ctx, tx, run,
			`UPDATE agents.parts SET status = 'stopped' WHERE run_id = $1 AND status IN ('waiting', 'reading', 'sorting')`,
			`UPDATE agents.chronology_runs SET status = 'stopped' WHERE id = $1 AND status IN ('planning', 'waiting', 'working')`)
	}))
}
