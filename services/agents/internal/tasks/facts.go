package tasks

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/facts"
	"legalai.local/legalai/services/agents/internal/job"
)

// kept gives the model the case facts this person's work in the thread uses, and
// where in the files each one comes from.
func kept(ctx context.Context, tx pgx.Tx, matter, thread uuid.UUID) (string, error) {
	all, err := facts.Saved(ctx, tx, matter, &thread)
	if err != nil {
		return "", err
	}
	told := make([]writer.Fact, len(all))
	for i, f := range all {
		told[i].Text = f.Text
		for _, from := range f.Sources {
			told[i].From = append(told[i].From, fmt.Sprintf("“%s”, page %d", from.Title, from.Page))
		}
	}
	return writer.Settled(told), nil
}

// wishes says how the firm wants answers written, and how the person who asked likes
// them. The firm's rules come apart as well, to be shown on a plan.
func (a *Activities) wishes(ctx context.Context, who authz.AccessScope) (told string, rules []string, err error) {
	if a.Preferences == nil {
		return "", nil, nil
	}
	r, err := a.Preferences.ListPreferences(authz.Pass(ctx, who), &corepb.ListPreferencesRequest{})
	if err != nil {
		return "", nil, job.Plain("reading the preferences", err)
	}
	return writer.FirmRules(r.ReviewRules) + writer.Liked(r.Texts), r.ReviewRules, nil
}

// proposeFact suggests a fact to save. It is not used until a person saves it, so
// a hostile document cannot plant one.
func (a *Activities) proposeFact(ctx context.Context, c call) (outcome, error) {
	out := outcome{text: "It is proposed. It counts only after a lawyer saves it.", summary: "Waits for a lawyer under Case facts"}
	return out, a.Base.DB.Write(ctx, c.who, func(tx pgx.Tx) error {
		labels, err := given(ctx, tx, c.task)
		if err != nil {
			return err
		}
		text := verifier.Note(c.input.Fact, labels, 500)
		if text == "" {
			return wrong("Send one short sentence, without naming a case.")
		}
		sources := []facts.Source{}
		for _, label := range c.input.Sources {
			label = strings.Trim(strings.ToUpper(strings.TrimSpace(label)), "[]()")
			var from facts.Source
			err := tx.QueryRow(ctx, `SELECT passage_id::text, title, page FROM agents.task_passages WHERE task_id=$1 AND 'S'||label=$2 AND kind='file'`, c.task, label).Scan(&from.PassageID, &from.Title, &from.Page)
			if err == pgx.ErrNoRows {
				return wrong("%s is not a passage from the matter's files.", label)
			}
			if err != nil {
				return err
			}
			if len(sources) < 8 && !slices.Contains(sources, from) {
				sources = append(sources, from)
			}
		}
		var same bool
		var waiting int
		if err := tx.QueryRow(ctx, `SELECT coalesce(bool_or(lower(text)=lower($2)), false), count(*) FILTER (WHERE state='proposed') FROM agents.facts WHERE matter_id=$1`, c.matter, text).Scan(&same, &waiting); err != nil {
			return err
		}
		if same {
			return wrong("That fact is already there.")
		}
		if waiting >= 20 {
			return wrong("Many facts already wait for the lawyer. Do not propose more.")
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents.facts (id,firm_id,matter_id,text,sources,state,task_id) VALUES ($1,$2,$3,$4,$5,'proposed',$6)`, uuid.Must(uuid.NewV7()), c.who.FirmID(), c.matter, text, sources, c.task)
		return err
	})
}
