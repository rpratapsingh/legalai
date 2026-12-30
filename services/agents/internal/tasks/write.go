package tasks

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/job"
)

// secondReading is what the lawyer sees of the writing and of the second reader's work.
type secondReading struct {
	State    string `json:"state"` // writing, reading, done or failed
	Checked  int    `json:"checked"`
	Repaired int    `json:"repaired"`
	Removed  int    `json:"removed"`
}

func (t task) reads(ctx context.Context, tx pgx.Tx, at secondReading) error {
	return t.show(ctx, tx, "second_reading:"+at.State, "second_reading", map[string]any{"secondReading": at})
}

// ask is what an answer is written from.
type ask struct {
	question, context string
	found             []writer.Source
	written           int  // what was shown before a worker died
	proposed          bool // a table, a draft or a review waits for the lawyer
}

func (a *Activities) gathered(ctx context.Context, t task) (out ask, err error) {
	limit := a.Sources
	if limit <= 0 {
		limit = defaultSources
	}
	wishes, _, err := a.wishes(ctx, t.who)
	if err != nil {
		return out, err
	}
	err = a.save(ctx, t.who, "reading what was found", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE kind IN ('paragraph','counterpoint')), count(*) FILTER (WHERE kind IN ('table','draft','contract'))>0 FROM agents.events WHERE task_id=$1`, t.id).Scan(&out.written, &out.proposed); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT CASE kind WHEN 'reply' THEN 'The lawyer answered: ' || (data->>'text') WHEN 'message' THEN 'The lawyer added: ' || (data->>'text') ELSE 'The lawyer changed the plan: ' || (data->'planDecision'->>'text') END
			FROM agents.events WHERE task_id=$1 AND (kind IN ('message','reply') OR kind='plan_decision' AND data->'planDecision'->>'how'='change') ORDER BY number`, t.id)
		if err != nil {
			return err
		}
		more, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		settled, err := kept(ctx, tx, t.matter, t.thread)
		if err != nil {
			return err
		}
		plan, err := approved(ctx, tx, t.id)
		if err != nil {
			return err
		}
		if len(plan.Assumptions) > 0 {
			settled += "The lawyer let these assumptions stand. They are not sources, so never cite them:\n- " + strings.Join(plan.Assumptions, "\n- ") + "\n"
		}
		out.context = strings.TrimSpace(settled + wishes + t.skill.Told())
		out.question = strings.Join(append([]string{t.skill.Question(t.body)}, more...), "\n")
		// The best of every search comes before the second best of any.
		rows, err = tx.Query(ctx, `SELECT kind, passage_id::text, title, body, citations, decided, paragraph, page FROM agents.task_passages WHERE task_id=$1 ORDER BY rank, label LIMIT $2`, t.id, limit)
		if err != nil {
			return err
		}
		out.found, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (s writer.Source, err error) {
			return s, row.Scan(&s.Kind, &s.ID, &s.Title, &s.Text, &s.Citations, &s.Decided, &s.Paragraph, &s.Page)
		})
		return err
	})
	return out, err
}

// Write turns what was found into checked paragraphs, with the same writer and
// checks as a quick answer. A second reader then holds the whole of it against the
// papers, and only what is left is shown. It returns how the task ends.
func (a *Activities) Write(ctx context.Context, id string) (string, error) {
	defer temporalx.KeepAlive(ctx)()
	agentTask, err := a.load(ctx, id)
	if err != nil {
		return "", err
	}
	from, err := a.gathered(ctx, agentTask)
	if err != nil {
		return "", err
	}
	if agentTask.writesDocument() {
		return a.writeDocument(agentTask.own(ctx), agentTask, from)
	}
	if from.written > 0 { // a worker died after everything was saved at once
		return "answered", nil
	}
	if len(from.found) == 0 {
		if from.proposed { // the table is the answer
			return "answered", nil
		}
		return "nothing_found", nil
	}
	if err := a.save(ctx, agentTask.who, "showing the writing", func(tx pgx.Tx) error { return agentTask.reads(ctx, tx, secondReading{State: "writing"}) }); err != nil {
		return "", err
	}
	began := time.Now()
	w := writer.Writer{Models: a.Models, Length: agentTask.length, Context: from.context}
	made, res, err := a.compose(ctx, w, agentTask, from)
	if err != nil {
		return "", job.Plain("writing the answer", err)
	}
	last := secondReading{State: "nothing to read"}
	if len(made) > 0 {
		if err := a.save(ctx, agentTask.who, "showing the check", func(tx pgx.Tx) error { return agentTask.reads(ctx, tx, secondReading{State: "reading"}) }); err != nil {
			return "", err
		}
		if made, last, err = second(ctx, w, agentTask, from, made); err != nil {
			return "", job.Plain("checking the answer", err)
		}
	}
	// Counts only: never the question or the answer.
	slog.InfoContext(ctx, "task answer finished", "shown", len(made), "removed", res.Reasons, "second_reader", last.State, "repaired", last.Repaired, "second_removed", last.Removed, "passages", len(from.found), "ms", time.Since(began).Milliseconds())
	if err := a.save(ctx, agentTask.who, "saving the answer", func(tx pgx.Tx) error {
		if last.State != "nothing to read" {
			if err := agentTask.reads(ctx, tx, last); err != nil {
				return err
			}
		}
		for i, p := range made {
			kind := "paragraph"
			if agentTask.argues() {
				kind = "counterpoint"
			}
			if err := agentTask.show(ctx, tx, fmt.Sprintf("%s:%d", kind, i+1), kind, p.shown(agentTask.argues())); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE agents.tasks SET removed=$2 WHERE id=$1`, id, res.Removed)
		return err
	}); err != nil {
		return "", err
	}
	if len(made) == 0 && !from.proposed {
		return "nothing_found", nil
	}
	return "answered", nil
}

// compose writes a counterview, or paragraphs. A paragraph is a point without a reply.
func (a *Activities) compose(ctx context.Context, w writer.Writer, t task, from ask) ([]madePoint, writer.Result, error) {
	var out []madePoint
	if t.argues() {
		sides, err := a.sides(ctx, t)
		if err != nil {
			return nil, writer.Result{}, err
		}
		all, res, err := w.Against(ctx, from.question, sides, from.found)
		for _, p := range all {
			out = append(out, madePoint(p))
		}
		return out, res, err
	}
	res, err := w.Write(ctx, from.question, from.found, func(text string, used []writer.Source, warning string) error {
		out = append(out, madePoint{Claim: writer.Block{Text: text, Sources: used, Warning: warning}})
		return nil
	})
	return out, res, err
}

type madePoint writer.Point

func (p madePoint) shown(counter bool) map[string]any {
	part := func(b writer.Block) map[string]any {
		out := map[string]any{"text": b.Text, "sources": list(b.Sources)}
		if b.Warning != "" {
			out["warning"] = b.Warning
		}
		return out
	}
	out := part(p.Claim)
	if counter {
		more := map[string]any{"strength": p.Strength}
		if p.Reply != nil {
			more["reply"] = part(*p.Reply)
		}
		out["counterpoint"] = more
	}
	return out
}

// second gives the whole answer to the second reader and puts it together again. A
// point goes with its reply; a reply can go alone.
func second(ctx context.Context, w writer.Writer, t task, from ask, all []madePoint) ([]madePoint, secondReading, error) {
	var blocks []writer.Block
	for _, p := range all {
		blocks = append(blocks, p.Claim)
		if p.Reply != nil {
			blocks = append(blocks, *p.Reply)
		}
	}
	question := from.question
	if t.argues() {
		question = "What could the other side argue about this, and how can we answer?\n" + question
	}
	left, res, err := w.Reread(ctx, question, from.found, blocks, t.argues())
	if err != nil {
		return nil, secondReading{}, err
	}
	at, out := 0, []madePoint{}
	for _, p := range all {
		claim := left[at]
		at++
		if p.Reply != nil {
			p.Reply = left[at]
			at++
		}
		if claim != nil {
			changed := claim.Text != p.Claim.Text
			if p.Claim = *claim; changed {
				p = madePoint(writer.Point(p).Again())
			}
			out = append(out, p)
		}
	}
	state := "failed"
	if res.Done {
		state = "done"
	}
	return out, secondReading{State: state, Checked: res.Checked, Repaired: res.Repaired, Removed: res.Removed}, nil
}
