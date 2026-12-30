package tasks

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/job"
	"legalai.local/legalai/services/agents/internal/written"
)

// secondDoubts is the note on words the second reader would have taken out of an answer.
const secondDoubts = "A second reader doubts this. Compare it with the source."

// writeDocument writes the document a lawyer ordered and saves it for that lawyer
// alone. The thread learns only that it exists. Wording without a source is kept and
// marked, as in a draft.
func (a *Activities) writeDocument(ctx context.Context, order task, from ask) (string, error) {
	var there bool
	if err := a.save(ctx, order.who, "looking for the document", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.written_documents WHERE task_id=$1)`, order.id).Scan(&there); err != nil || there {
			return err
		}
		return order.reads(ctx, tx, secondReading{State: "writing"})
	}); err != nil {
		return "", err
	}
	if there { // a worker died after everything was saved at once
		return "answered", nil
	}
	began := time.Now()
	type piece struct {
		writer.Block
		note string
	}
	var made []piece
	said, repeats := map[string]bool{}, 0
	// A small model may go round in circles. A whole sentence stands in a document once.
	add := func(p piece) {
		words := strings.Fields(p.Text)
		if key := strings.ToLower(strings.Join(words, " ")); len(words) < 5 || !said[key] {
			said[key] = true
			made = append(made, p)
			return
		}
		repeats++
	}
	w := writer.Writer{Models: a.Models, Job: a.Draft.Job, Rules: a.Draft.Document, Context: from.context, Unsourced: func(text string) error {
		add(piece{Block: writer.Block{Text: text}, note: written.NoSource})
		return nil
	}}
	question := "Write the whole document that the lawyer asks for:\n" + from.question
	switch order.length { // the writer's own lengths are for answers: a short one has two points
	case writer.Short:
		question += "\nKeep the document short."
	case writer.Long:
		question += "\nMake the document detailed."
	}
	res, err := w.Write(ctx, question, from.found, func(text string, used []writer.Source, warning string) error {
		var texts []string
		for _, s := range used {
			texts = append(texts, s.Text)
		}
		if doubt.OnlyOrdered(text, texts...) {
			warning = doubt.Obeyed
		}
		add(piece{writer.Block{Text: text, Sources: used, Warning: warning}, warning})
		return nil
	})
	if err != nil {
		return "", job.Plain("writing the document", err)
	}
	// The second reader holds what names a source against the papers. What names none is
	// for the lawyer anyway.
	var sourced []writer.Block
	var at []int
	for i, p := range made {
		if len(p.Sources) > 0 {
			sourced, at = append(sourced, p.Block), append(at, i)
		}
	}
	last := secondReading{State: "nothing to read"}
	if len(sourced) > 0 {
		if err := a.save(ctx, order.who, "showing the check", func(tx pgx.Tx) error { return order.reads(ctx, tx, secondReading{State: "reading"}) }); err != nil {
			return "", err
		}
		left, read, err := w.Reread(ctx, question, from.found, sourced, false)
		if err != nil {
			return "", job.Plain("checking the document", err)
		}
		last = secondReading{State: "failed", Checked: read.Checked, Repaired: read.Repaired, Removed: read.Removed}
		if read.Done {
			last.State = "done"
		}
		for i, b := range left {
			p := &made[at[i]]
			switch {
			case b != nil:
				p.Block, p.note = *b, b.Warning
			case verifier.MayStand(p.Text):
				p.note = secondDoubts
				last.Removed-- // it stays, with a mark
			default:
				p.Text = ""
			}
		}
	}
	var blocks []written.Block
	for _, p := range made {
		if text := strings.TrimSpace(p.Text); text != "" {
			blocks = append(blocks, written.New(text, p.note, cites(p.Sources)))
		}
	}
	// Counts only: never what was asked or written.
	slog.InfoContext(ctx, "document written", "blocks", len(blocks), "open", written.Open(blocks), "removed", res.Reasons, "repeats", repeats, "second_reader", last.State, "passages", len(from.found), "ms", time.Since(began).Milliseconds())
	if len(blocks) == 0 {
		return "nothing_found", nil
	}
	return "answered", a.save(ctx, order.who, "saving the document", func(tx pgx.Tx) error {
		// Work that was stopped, or whose file was erased meanwhile, leaves nothing behind.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM agents.tasks WHERE id=$1 AND status='working' FOR UPDATE`, order.id).Scan(&one); err != nil {
			return err // no such row ends the step for good: another try would only write it again
		}
		if last.State != "nothing to read" {
			if err := order.reads(ctx, tx, last); err != nil {
				return err
			}
		}
		id := uuid.Must(uuid.NewV7())
		if _, err := tx.Exec(ctx, `INSERT INTO agents.written_documents (id,firm_id,matter_id,thread_id,task_id,title,made_by,open) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`,
			id, order.who.FirmID(), order.matter, order.thread, order.id, written.Title(order.body), order.who.PersonID(), written.Open(blocks)); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO agents.written_versions (id,firm_id,matter_id,document_id,number,blocks,made_by) VALUES ($1,$2,$3,$4,1,$5,$6)`,
			uuid.New(), order.who.FirmID(), order.matter, id, blocks, order.who.PersonID()); err != nil {
			return err
		}
		if err := order.show(ctx, tx, "written_document", "written_document", map[string]any{"writtenDocument": map[string]any{"id": id}}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.tasks SET removed=$2 WHERE id=$1`, order.id, res.Removed)
		return err
	})
}

func cites(all []writer.Source) (out []written.Source) {
	for _, s := range all {
		out = append(out, written.Source{Kind: s.Kind, PassageID: s.ID, Title: s.Title, Citations: append([]string{}, s.Citations...), Decided: s.Decided, Paragraph: s.Paragraph, Page: s.Page})
	}
	return out
}
