package tasks

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/verifier"
)

// Column is one question of a table the agent proposes.
type Column struct {
	Title    string   `json:"title"`
	Question string   `json:"question"`
	Kind     string   `json:"kind"`
	Choices  []string `json:"choices"`
}

type file struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// proposeTable shows a table the lawyer can make with one click. Nothing is read
// and nothing is saved but the proposal itself.
func (a *Activities) proposeTable(ctx context.Context, t task, step string, in input) error {
	out, shown, err := a.proposal(ctx, t, step, in)
	return a.propose(ctx, t, step, "table", out, shown, err)
}

// propose puts a card in the thread. Without something to show, the model is told
// what it can put right.
func (a *Activities) propose(ctx context.Context, t task, step, kind, out string, shown map[string]any, err error) error {
	if err != nil {
		return err
	}
	if shown == nil {
		return a.finishStep(ctx, t, step, "failed", outcome{text: out}, nil)
	}
	return a.save(ctx, t.who, "saving the proposal", func(tx pgx.Tx) error {
		if err := t.show(ctx, tx, kind+":"+step, kind, map[string]any{kind: shown}); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.steps SET status='done', result=$2 WHERE id=$1`, step, out)
		return err
	})
}

// proposal checks the model's input. Without something to show, the text says
// what the model can put right.
func (a *Activities) proposal(ctx context.Context, t task, step string, in input) (string, map[string]any, error) {
	var labels map[string]string
	if err := a.save(ctx, t.who, "reading the labels", func(tx pgx.Tx) (err error) { labels, err = given(ctx, tx, t.id); return err }); err != nil {
		return "", nil, err
	}
	title := verifier.Note(in.Title, labels, 120)
	if title == "" || len(in.Columns) == 0 || len(in.Columns) > a.Table.Limits.Columns {
		return fmt.Sprintf("Send a short title and one to %d columns.", a.Table.Limits.Columns), nil, nil
	}
	columns := []Column{}
	for _, c := range in.Columns {
		c.Title, c.Question = verifier.Note(c.Title, labels, 80), verifier.Note(c.Question, labels, 500)
		choices := []string{}
		if c.Kind == "choice" {
			seen := map[string]bool{}
			for _, x := range c.Choices {
				if x = verifier.Note(x, labels, 60); x != "" && !seen[strings.ToLower(x)] {
					seen[strings.ToLower(x)] = true
					choices = append(choices, x)
				}
			}
		}
		switch {
		case c.Title == "" || c.Question == "":
			return "Each column needs a title and a question, without naming a case.", nil, nil
		case c.Kind != "text" && c.Kind != "yes_no" && c.Kind != "date" && c.Kind != "amount" && c.Kind != "choice":
			return "A column's kind is text, yes_no, date, amount or choice.", nil, nil
		case c.Kind == "choice" && (len(choices) < 2 || len(choices) > 8):
			return "A choice column needs two to eight choices.", nil, nil
		}
		c.Choices = choices
		columns = append(columns, c)
	}
	docs, err := a.ready(ctx, call{project: t.project, who: t.who})
	if err != nil {
		return "", nil, err
	}
	chosen := docs
	if len(in.Documents) > 0 {
		chosen = []*corepb.ReadyDocument{}
		for _, name := range in.Documents {
			d := find(docs, name)
			if d == nil {
				return fmt.Sprintf("There is no file called %q. Call list_documents to see the names.", name), nil, nil
			}
			chosen = append(chosen, d)
		}
	}
	l := a.Table.Limits
	if len(chosen) == 0 {
		return "There are no files in this matter yet, so a table would be empty.", nil, nil
	}
	if len(chosen) > l.Files || len(chosen)*len(columns) > l.Cells {
		return fmt.Sprintf("One table holds up to %d files and %d cells. Name the files that matter.", l.Files, l.Cells), nil, nil
	}
	files := []file{}
	for _, d := range chosen {
		files = append(files, file{d.Id, d.Name})
	}
	return "The lawyer sees the proposal and decides. The table does not exist yet, so do not say that it was made.",
		map[string]any{"id": step, "title": title, "columns": columns, "files": files}, nil
}
