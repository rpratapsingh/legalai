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
	"legalai.local/legalai/services/agents/internal/problems"
)

// proposeProblem puts a problem on the matter's list as a proposal. It needs a
// quote from a file for each source, and the same check as any other claim.
func (a *Activities) proposeProblem(ctx context.Context, toolCall call) (outcome, error) {
	asked := toolCall.input
	if asked.Kind != problems.Risk && asked.Kind != problems.Missing && asked.Kind != problems.Contradiction {
		return outcome{}, wrong("A problem's kind is risk, missing_paper or contradiction.")
	}
	need := 1
	if asked.Kind == problems.Contradiction {
		need = 2
	}
	if len(asked.Evidence) < need || len(asked.Evidence) > 4 {
		return outcome{}, wrong("Send the passages it rests on, each with an exact quote. A contradiction needs two.")
	}
	given, sources, places := map[string]string{}, []*mpb.Source{}, []problems.Place{}
	var labels, named []string
	for _, e := range asked.Evidence {
		toolCall.input.Source = e.Source
		label := strings.Trim(strings.ToUpper(strings.TrimSpace(e.Source)), "[]()")
		var kind, id, file, body, wanted string
		var page int
		err := a.Base.DB.Write(ctx, toolCall.who, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `SELECT kind, passage_id::text, title, body, page, (SELECT body FROM agents.tasks WHERE id=$1) FROM agents.task_passages WHERE task_id=$1 AND 'S'||label=$2`, toolCall.task, label).Scan(&kind, &id, &file, &body, &page, &wanted)
		})
		if err == pgx.ErrNoRows {
			return outcome{}, wrong("No passage has the label %s.", e.Source)
		}
		if err != nil {
			return outcome{}, err
		}
		if kind != string(writer.File) {
			return outcome{}, wrong("A problem is about the matter's files. %s does not come from one.", label)
		}
		if len(strings.Fields(e.Quote)) < 3 || !quote.In(body, e.Quote) {
			return outcome{}, wrong("The quote is not in %s word for word. Copy a shorter one.", label)
		}
		if slices.Contains(labels, label) {
			return outcome{}, wrong("Name each passage once.")
		}
		labels = append(labels, label)
		given[label] = body
		named = append(named, wanted, file)
		sources = append(sources, &mpb.Source{Id: label, Text: "(Document from the case)\n" + body, PassageId: id})
		places = append(places, problems.Place{Passage: id, File: file, Page: page, Quote: strings.TrimSpace(e.Quote)})
	}
	title := strings.TrimSpace(verifier.WithoutLabels(asked.Title, given))
	if title == "" || len([]rune(title)) > 300 {
		return outcome{}, wrong("Give the problem a title of one plain sentence.")
	}
	why, err := verifier.Check(ctx, verifier.Paragraph{Text: title, Sources: labels, Named: named}, given, writer.Support(a.Models, "What problem do these passages show?", sources))
	if err != nil {
		return outcome{}, err
	}
	if why != verifier.OK {
		return outcome{}, wrong("The passages do not back that up, so it was not proposed: %s.", why)
	}
	serious := asked.Serious
	if serious != "high" && serious != "low" {
		serious = "medium"
	}
	if err := a.Base.DB.Write(ctx, toolCall.who, func(tx pgx.Tx) error {
		return problems.Save(ctx, tx, toolCall.who.FirmID(), toolCall.matter, problems.Found{Kind: asked.Kind, Serious: serious, Title: title, Places: places, Task: toolCall.task})
	}); err != nil {
		return outcome{}, err
	}
	return outcome{text: "It is on the matter's list of problems as a proposal. A lawyer accepts or dismisses it.", summary: "Waits for a lawyer under Findings"}, nil
}
