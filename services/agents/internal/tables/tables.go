// Package tables fills review tables: files as rows, questions as columns. Each
// cell is one reading of one file, from start to end, for one question. Temporal
// holds only IDs.
package tables

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/guard"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
)

const (
	WorkflowName = "FillTable"
	Prefix       = "Table" // before each step's name, since tasks have a Finish too
	Signal       = "table"
	Longest      = 7 * 24 * time.Hour

	perRound  = 200 // cells handed to Temporal at once
	rounds    = 5   // then the workflow starts afresh, because its history is limited
	mostFound = 5   // answers kept from one cell
)

func steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat, WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{job.NoAccess}}})
}

// FillTable reads every cell that waits in this run. A cell that fails does not
// stop the others, and a run that stops can be taken up again.
func FillTable(ctx workflow.Context, fill string, parallel int) error {
	clean, _ := workflow.NewDisconnectedContext(ctx)
	end := func(status string, cause error) error {
		var err error
		if !job.Is(cause, job.NoAccess) {
			err = workflow.ExecuteActivity(steps(clean, time.Minute, 0, 20), Prefix+"Finish", fill, status).Get(clean, nil)
		}
		if job.Is(cause, job.NoAccess) || job.Is(err, job.NoAccess) {
			return workflow.ExecuteActivity(steps(clean, time.Minute, 0, 20), Prefix+"Abandon", fill).Get(clean, nil)
		}
		return err
	}
	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	stopped := false
	workflow.Go(work, func(c workflow.Context) {
		s := workflow.NewSelector(c)
		s.AddReceive(workflow.GetSignalChannel(ctx, Signal), func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(c, nil); stopped = true; cancel() })
		s.AddReceive(c.Done(), func(workflow.ReceiveChannel, bool) {})
		s.Select(c)
	})
	over := func(err error) error {
		if stopped {
			return end("stopped", nil)
		}
		return end("failed", err)
	}
	if err := workflow.ExecuteActivity(steps(work, 30*time.Minute, temporalx.DeadAfter, 5), Prefix+"Admit", fill).Get(work, nil); err != nil {
		return over(err)
	}
	for range rounds {
		var cells []string
		if err := workflow.ExecuteActivity(steps(work, time.Minute, 0, 10), Prefix+"Next", fill).Get(work, &cells); err != nil {
			return over(err)
		}
		if len(cells) == 0 {
			return end("done", nil)
		}
		if err := readAll(work, fill, cells, parallel); err != nil {
			return over(err)
		}
	}
	return workflow.NewContinueAsNewError(ctx, WorkflowName, fill, parallel)
}

func readAll(ctx workflow.Context, fill string, cells []string, parallel int) error {
	slots, all := workflow.NewSemaphore(ctx, int64(max(parallel, 1))), workflow.NewWaitGroup(ctx)
	var lost error
	for _, cell := range cells {
		if err := slots.Acquire(ctx, 1); err != nil || lost != nil {
			break
		}
		all.Add(1)
		workflow.Go(ctx, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			err := workflow.ExecuteActivity(steps(c, 6*time.Hour, temporalx.DeadAfter, 5), Prefix+"ReadCell", fill, cell).Get(c, nil)
			if err != nil && !job.Is(err, job.NoAccess) && !temporal.IsCanceledError(err) {
				err = workflow.ExecuteActivity(steps(c, time.Minute, 0, 8), Prefix+"CellFailed", fill, cell).Get(c, nil)
			}
			if err != nil {
				lost = cmp.Or(lost, err)
			}
		})
	}
	all.Wait(ctx)
	return cmp.Or(lost, ctx.Err())
}

// Activities do the work. Base is a field, so its helpers are not offered to
// Temporal as steps.
type Activities struct {
	Base   job.Base
	Files  spb.SearchServiceClient
	Models mpb.ModelGatewayServiceClient
	Recipe recipes.Table
	// Batch is how many passages the model reads at once; 0 means 8.
	Batch int
}

// Admit checks each new question once: it must be legal work, like any request.
func (a *Activities) Admit(ctx context.Context, fill string) error {
	defer temporalx.KeepAlive(ctx)()
	who, _, err := a.Base.Open(ctx, fill)
	if err != nil {
		return err
	}
	type column struct{ id, question string }
	var waiting []column
	if err := a.Base.Save(ctx, who, "opening the table", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT c.id::text, c.question FROM agents.table_columns c WHERE c.allowed IS NULL AND EXISTS (SELECT 1 FROM agents.table_cells x WHERE x.column_id=c.id AND x.fill_id=$1) ORDER BY c.position`, fill)
		if err != nil {
			return err
		}
		waiting, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (c column, err error) { return c, row.Scan(&c.id, &c.question) })
		return err
	}); err != nil {
		return err
	}
	for _, c := range waiting {
		d := guard.Check(ctx, func(x context.Context, rules, u, s string) (string, error) {
			return writer.Ask(x, a.Models, "scope_check", rules, nil, u, s)
		}, "About a document in a legal matter: "+c.question)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if who, _, err = a.Base.Open(ctx, fill); err != nil {
			return err
		}
		if err := a.Base.Save(ctx, who, "saving the question", func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `UPDATE agents.table_columns SET allowed=$2 WHERE id=$1`, c.id, d != guard.Refused); err != nil || d != guard.Refused {
				return err
			}
			_, err := tx.Exec(ctx, `UPDATE agents.table_cells SET status='failed', note='legalAI does not answer this kind of question.' WHERE column_id=$1 AND status IN ('queued','reading')`, c.id)
			return err
		}); err != nil {
			return err
		}
	}
	return nil
}

// Next gives the cells that still wait, row by row, so whole files fill up first.
func (a *Activities) Next(ctx context.Context, fill string) (ids []string, err error) {
	who, _, err := a.Base.Open(ctx, fill)
	if err != nil {
		return nil, err
	}
	err = a.Base.Save(ctx, who, "listing the cells", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM agents.table_cells WHERE fill_id=$1 AND status IN ('queued','reading') ORDER BY position LIMIT $2`, fill, perRound)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

type cell struct {
	id, document, name, question, kind, unread string
	choices                                    []string
	from                                       int
	open                                       bool // false when it is over, or was stopped
}

// begin opens a cell and marks it as being read in one statement. In two, a stop
// that came between them would be undone and the cell would look busy for ever.
func (a *Activities) begin(ctx context.Context, who authz.AccessScope, fill, id string) (c cell, err error) {
	c.id = id
	err = a.Base.Save(ctx, who, "starting the cell", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE agents.table_cells x SET status='reading' FROM agents.table_columns c, agents.table_rows r
			WHERE x.id=$1 AND x.fill_id=$2 AND x.status IN ('queued','reading') AND c.id=x.column_id AND r.table_id=x.table_id AND r.file_id=x.file_id
			RETURNING x.file_id::text, r.name, c.question, c.kind, c.choices, r.unread, x.read_to`, id, fill).
			Scan(&c.document, &c.name, &c.question, &c.kind, &c.choices, &c.unread, &c.from)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		c.open = err == nil
		return err
	})
	return c, err
}

// ReadCell reads the file a few passages at a time and saves how far it got, so
// a crash costs one batch.
func (a *Activities) ReadCell(ctx context.Context, fill, id string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, fill)
	if err != nil {
		return err
	}
	tableCell, err := a.begin(ctx, who, fill, id)
	if err != nil || !tableCell.open {
		return err
	}
	batch := cmp.Or(a.Batch, 8)
	for from := tableCell.from; ; {
		if from > tableCell.from { // the identity lasts one minute
			if who, _, err = a.Base.Open(ctx, fill); err != nil {
				return err
			}
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: tableCell.document, FromOrdinal: int32(from), Limit: int32(batch)})
		if err != nil {
			return job.Plain("reading the file", err)
		}
		if len(l.Passages) == 0 {
			break
		}
		next := int(l.Passages[len(l.Passages)-1].Ordinal) + 1
		points, removed, ordered, err := a.ask(ctx, tableCell, l.Passages)
		if err != nil {
			return job.Plain("reading for the question", err)
		}
		if who, _, err = a.Base.Open(ctx, fill); err != nil {
			return err
		}
		if err := a.Base.Save(ctx, who, "saving the answers", func(tx pgx.Tx) error {
			for i, p := range points {
				if _, err := tx.Exec(ctx, `INSERT INTO agents.cell_points (cell_id,number,firm_id,matter_id,answer,value,quote,passage_id,page,doubt) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT DO NOTHING`,
					id, from*100+i+1, who.FirmID(), matter, p.shown, p.value, p.quote, p.passage, p.page, p.doubt); err != nil {
					return err
				}
			}
			note := ""
			if ordered {
				note = doubt.Order
			}
			_, err := tx.Exec(ctx, `UPDATE agents.table_cells SET read_to=$2, removed=removed+$3, note=CASE WHEN $4='' THEN note ELSE $4 END WHERE id=$1 AND status='reading'`, id, next, removed, note)
			return err
		}); err != nil {
			return err
		}
		if from = next; len(l.Passages) < batch {
			break
		}
	}
	differs, err := a.elsewhere(ctx, fill, tableCell)
	if err != nil {
		return err
	}
	if who, _, err = a.Base.Open(ctx, fill); err != nil {
		return err
	}
	return a.endCell(ctx, who, tableCell, differs)
}

// elsewhere goes through the whole file once more, with plain code, when one sum or
// date was found. The place that changes it may be many pages further on.
func (a *Activities) elsewhere(ctx context.Context, fill string, c cell) (bool, error) {
	about := doubt.About(c.question)
	if c.kind != Amount && c.kind != Date || len(about) == 0 {
		return false, nil
	}
	who, _, err := a.Base.Open(ctx, fill)
	if err != nil {
		return false, err
	}
	var answers []string
	if err := a.Base.Save(ctx, who, "looking at what was found", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT DISTINCT answer FROM agents.cell_points WHERE cell_id=$1`, c.id)
		if err != nil {
			return err
		}
		answers, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil || len(answers) != 1 {
		return false, err
	}
	for from := 0; ; {
		if who, _, err = a.Base.Open(ctx, fill); err != nil {
			return false, err
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: c.document, FromOrdinal: int32(from), Limit: 50})
		if err != nil {
			return false, job.Plain("reading the file again", err)
		}
		for _, p := range l.Passages {
			if doubt.Differs(about, answers[0], p.Text) {
				return true, nil
			}
		}
		if len(l.Passages) < 50 {
			return false, nil
		}
		from = int(l.Passages[len(l.Passages)-1].Ordinal) + 1
	}
}

type point struct {
	shown, value, quote, passage string
	doubt                        string // why a lawyer should look first
	page                         int32
}

const schema = `{"type":"object","properties":{"answers":{"type":"array","maxItems":5,"items":{"type":"object","properties":{"answer":{"type":"string"},"source":{"type":"string"},"quote":{"type":"string"}},"required":["answer","source","quote"]}}},"required":["answers"]}`

// hint tells the model the shape of the answer it should give.
func (c cell) hint() string {
	switch c.kind {
	case YesNo:
		return "Answer yes or no, and quote the words that decide it."
	case Date:
		return "Answer with one full date, and quote the words that hold it."
	case Amount:
		return "Answer with one amount of money, and quote the words that hold it."
	case Choice:
		return "Answer with exactly one of these: " + strings.Join(c.choices, "; ") + "."
	}
	return "Answer in one or two short sentences."
}

func (c cell) claim(answer string) string {
	if c.kind == Text {
		return answer
	}
	return fmt.Sprintf("The answer to the question is: %s.", answer)
}

// ask gets answers from a few passages and keeps those that hold up: the quote is
// there word for word, the value fits the column, and the passage supports it. A
// sentence that gives orders to an AI is no answer, and the cell says that it is there.
func (a *Activities) ask(ctx context.Context, tableCell cell, passages []*spb.Passage) (out []point, removed int, ordered bool, err error) {
	given, at := map[string]string{}, map[string]*spb.Passage{}
	var sources []*mpb.Source
	for i, p := range passages {
		label := fmt.Sprintf("S%d", i+1)
		given[label], at[label] = p.Text, p
		sources = append(sources, &mpb.Source{Id: label, Text: "(Document from the case)\n" + p.Text, PassageId: p.Id})
	}
	prompt := "Question:\n" + tableCell.question + "\n" + tableCell.hint()
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Rules, sources, prompt, schema)
	if err != nil {
		return nil, 0, false, err
	}
	var reply struct {
		Answers []struct{ Answer, Source, Quote string }
	}
	if json.Unmarshal([]byte(raw), &reply) != nil {
		return nil, 1, false, nil // a reply we cannot read is an answer we do not show
	}
	support := writer.Support(a.Models, tableCell.question, sources)
	for _, r := range reply.Answers {
		label := strings.Trim(strings.ToUpper(strings.TrimSpace(r.Source)), "[]()")
		if strings.TrimSpace(r.Answer) == "" || strings.TrimSpace(r.Quote) == "" {
			removed++
			continue
		}
		shown, value, ok := settle(tableCell.kind, tableCell.choices, verifier.WithoutLabels(r.Answer, given), r.Quote)
		if !ok {
			removed++
			continue
		}
		if doubt.Ordered(given[label], r.Quote) {
			removed, ordered = removed+1, true
			continue
		}
		why, err := verifier.Check(ctx, verifier.Paragraph{Text: tableCell.claim(shown), Sources: []string{label}, Quote: r.Quote, Named: append([]string{tableCell.question, tableCell.name}, tableCell.choices...)}, given, support)
		if err != nil {
			return nil, 0, false, err
		}
		if why != verifier.OK {
			removed++
			continue
		}
		if slices.ContainsFunc(out, func(p point) bool { return p.shown == shown }) {
			continue
		}
		out = append(out, point{shown, value, strings.TrimSpace(r.Quote), at[label].Id, tableCell.look(given[label], r.Quote), at[label].Page})
	}
	return out, removed, ordered, nil
}

// look says why a lawyer should check an answer first. Answers in words are read
// anyway, so this is for those that look settled at a glance.
func (c cell) look(source, quoted string) string {
	if c.kind == Text || c.kind == Choice || doubt.Speaks(doubt.About(c.question), source, quoted) {
		return ""
	}
	return doubt.Far
}

// endCell sums up what was found in the whole file. Two different answers to a
// question that has one are for a lawyer to settle, never for us to choose from.
func (a *Activities) endCell(ctx context.Context, who authz.AccessScope, tableCell cell, differs bool) error {
	return a.Base.Save(ctx, who, "ending the cell", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT answer, min(value), max(doubt) FROM agents.cell_points WHERE cell_id=$1 GROUP BY answer ORDER BY min(number)`, tableCell.id)
		if err != nil {
			return err
		}
		type found struct{ Answer, Value, Doubt string }
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[found])
		if err != nil {
			return err
		}
		// An order to an AI was noted while reading.
		state, answer, value, note := "found", "", "", ""
		if err := tx.QueryRow(ctx, `SELECT note FROM agents.table_cells WHERE id=$1`, tableCell.id).Scan(&note); err != nil {
			return err
		}
		if note != "" {
			state = "check"
		}
		var answers []string
		for _, f := range all[:min(len(all), mostFound)] {
			answers = append(answers, f.Answer)
		}
		switch {
		case len(all) == 0 && tableCell.unread != "":
			state, note = "check", "Nothing found, but these pages could not be read: "+tableCell.unread+"."
		case len(all) == 0 && note != "":
		case len(all) == 0:
			state = "not_found"
		case len(all) == 1:
			answer, value = all[0].Answer, all[0].Value
			why := all[0].Doubt
			if differs {
				why = doubt.Another
			}
			if why != "" {
				state, note = "check", strings.TrimSpace(why+" "+note)
			}
		case tableCell.kind == Text:
			answer = strings.Join(answers, "\n")
			if len(all) > mostFound {
				state, note = "check", "The file says more on this than is shown."
			}
		default:
			state, answer, note = "check", strings.Join(answers, "\n"), "The file gives more than one answer."
		}
		_, err = tx.Exec(ctx, `UPDATE agents.table_cells SET status=$2, answer=$3, value=$4, note=$5 WHERE id=$1 AND status IN ('queued','reading')`, tableCell.id, state, answer, value, note)
		return err
	})
}

// CellFailed records that a file could not be read for a question.
func (a *Activities) CellFailed(ctx context.Context, fill, id string) error {
	who, _, err := a.Base.Open(ctx, fill)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.table_cells SET status='failed', note='This file could not be read for this question. Try again.' WHERE id=$1 AND fill_id=$2 AND status IN ('queued','reading')`, id, fill)
		return err
	})
}

// Finish closes the run and gives back the person's identity.
func (a *Activities) Finish(ctx context.Context, fill, status string) error {
	who, _, err := a.Base.Open(ctx, fill)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "finishing the table", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.table_cells SET status='stopped' WHERE fill_id=$1 AND status IN ('queued','reading')`, fill); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.table_fills SET status=$2, finished_at=clock_timestamp() WHERE id=$1 AND status='working'`, fill, status)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: fill})
	return job.Plain("ending the work", err)
}

// Abandon ends the run when the person can no longer edit the matter.
func (a *Activities) Abandon(ctx context.Context, fill string) error {
	id, err := uuid.Parse(fill)
	if err != nil {
		return errors.New("the run has no ID")
	}
	return job.Plain("stopping the table", a.Base.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return job.Stop(ctx, tx, id,
			`UPDATE agents.table_cells SET status = 'stopped' WHERE fill_id = $1 AND status IN ('queued', 'reading')`,
			`UPDATE agents.table_fills SET status = 'stopped' WHERE id = $1 AND status = 'working'`)
	}))
}
