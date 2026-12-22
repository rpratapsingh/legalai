package tasks

import (
	"context"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/issues"
)

// proposeFinding puts a problem on the matter's list as a proposal. It needs a
// quote from a file for each source, and the same check as any other claim.
func (a *Activities) proposeFinding(ctx context.Context, c call) (outcome, error) {
	in := c.input
	if in.Kind != issues.Risk && in.Kind != issues.Missing && in.Kind != issues.Contradiction {
		return outcome{}, wrong("A finding's kind is risk, missing_paper or contradiction.")
	}
	need := 1
	if in.Kind == issues.Contradiction {
		need = 2
	}
	if len(in.Evidence) < need || len(in.Evidence) > 4 {
		return outcome{}, wrong("Send the passages it rests on, each with an exact quote. A contradiction needs two.")
	}
	given, sources, places := map[string]string{}, []*mpb.Source{}, []issues.Place{}
	var labels []string
	for _, e := range in.Evidence {
		c.input.Source = e.Source
		label := strings.Trim(strings.ToUpper(strings.TrimSpace(e.Source)), "[]()")
		var kind, id, file, body string
		var page int
		err := a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT kind, passage_id::text, title, body, page FROM agents.task_passages WHERE task_id=$1 AND 'S'||label=$2`, c.task, label).Scan(&kind, &id, &file, &body, &page)
		})
		if err == pgx.ErrNoRows {
			return outcome{}, wrong("No passage has the label %s.", e.Source)
		}
		if err != nil {
			return outcome{}, err
		}
		if kind != string(writer.File) {
			return outcome{}, wrong("A finding is about the matter's files. %s does not come from one.", label)
		}
		if len(strings.Fields(e.Quote)) < 3 || !quote.In(body, e.Quote) {
			return outcome{}, wrong("The quote is not in %s word for word. Copy a shorter one.", label)
		}
		if slices.Contains(labels, label) {
			return outcome{}, wrong("Name each passage once.")
		}
		labels = append(labels, label)
		given[label] = body
		sources = append(sources, &mpb.Source{Id: label, Text: "(Document from the case)\n" + body, PassageId: id})
		places = append(places, issues.Place{Passage: id, File: file, Page: page, Quote: strings.TrimSpace(e.Quote)})
	}
	title := strings.TrimSpace(verifier.WithoutLabels(in.Title, given))
	if title == "" || len([]rune(title)) > 300 {
		return outcome{}, wrong("Give the finding a title of one plain sentence.")
	}
	why, err := verifier.Check(ctx, verifier.Paragraph{Text: title, Sources: labels}, given, writer.Support(a.Models, "What problem do these passages show?", sources))
	if err != nil {
		return outcome{}, err
	}
	if why != verifier.OK {
		return outcome{}, wrong("The passages do not back that up, so it was not proposed: %s.", why)
	}
	serious := in.Serious
	if serious != "high" && serious != "low" {
		serious = "medium"
	}
	if err := a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
		return issues.Save(ctx, tx, c.who.FirmID(), c.project, issues.Found{Kind: in.Kind, Serious: serious, Title: title, Places: places, Task: c.task})
	}); err != nil {
		return outcome{}, err
	}
	return outcome{text: "It is on the list of findings as a proposal. A lawyer accepts or dismisses it.", summary: "Waits for a lawyer under Findings"}, nil
}
