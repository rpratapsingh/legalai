// Package contracts holds a contract against a playbook. For each rule it reads
// the whole contract, judges what it found, and may propose one edit. Our code
// checks every quote, and only a lawyer accepts an edit. Temporal holds only IDs.
package contracts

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
	"go.temporal.io/sdk/workflow"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/doubt"
	"legalai.local/legalai/libs/go/quote"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/recipes"
	"legalai.local/legalai/services/agents/internal/job"
)

const (
	WorkflowName = "ReviewContract"
	Prefix       = "Contract"
	Signal       = "contract"
	Longest      = 48 * time.Hour
)

// ReviewContract goes through every rule that waits in this run.
func ReviewContract(ctx workflow.Context, run string, parallel int) error {
	return job.Each(ctx, Prefix, Signal, run, parallel, 6*time.Hour)
}

type Activities struct {
	Base   job.Base
	Files  spb.SearchServiceClient
	Models mpb.ModelGatewayServiceClient
	Recipe recipes.Contract
	// Batch is how many passages the model reads at once; 0 means 8.
	Batch int
}

func (a *Activities) Next(ctx context.Context, run string) (ids []string, err error) {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return nil, err
	}
	err = a.Base.Save(ctx, who, "listing the rules", func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id::text FROM agents.contract_rules WHERE run_id=$1 AND status IN ('queued','reading') ORDER BY position`, run)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return ids, err
}

type rule struct {
	id, review, document, unread         string
	topic, want, fallback, never, clause string
	required                             bool
	from                                 int
	open                                 bool // false when it is over, or was stopped
}

// words is the rule without the firm's wording, which a model could take for the
// contract's.
func (r rule) words() string {
	out := "Topic: " + r.topic + "\nWe want: " + r.want
	if r.fallback != "" {
		out += "\nWe can accept: " + r.fallback
	}
	if r.never != "" {
		out += "\nWe never accept: " + r.never
	}
	return out
}

func (a *Activities) begin(ctx context.Context, who authz.AccessScope, run, id string) (r rule, err error) {
	r.id = id
	err = a.Base.Save(ctx, who, "starting the rule", func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE agents.contract_rules r SET status='reading' FROM agents.contract_reviews c WHERE r.id=$1 AND r.run_id=$2 AND r.status IN ('queued','reading') AND c.id=r.review_id
			RETURNING c.id::text, c.file_id::text, c.unread, r.topic, r.want, r.fallback, r.never, r.clause, r.required, r.read_to`, id, run).
			Scan(&r.review, &r.document, &r.unread, &r.topic, &r.want, &r.fallback, &r.never, &r.clause, &r.required, &r.from)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		r.open = err == nil
		return err
	})
	return r, err
}

// Do reads the contract for one rule, a few passages at a time, and saves how far
// it got, so a crash costs one batch. Then it judges what was found.
func (a *Activities) Do(ctx context.Context, run, id string) error {
	defer temporalx.KeepAlive(ctx)()
	who, matter, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	playbookRule, err := a.begin(ctx, who, run, id)
	if err != nil || !playbookRule.open {
		return err
	}
	batch := cmp.Or(a.Batch, 8)
	for from := playbookRule.from; ; {
		if from > playbookRule.from { // the identity lasts one minute
			if who, _, err = a.Base.Open(ctx, run); err != nil {
				return err
			}
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: playbookRule.document, FromOrdinal: int32(from), Limit: int32(batch)})
		if err != nil {
			return job.Plain("reading the contract", err)
		}
		if len(l.Passages) == 0 {
			break
		}
		next := int(l.Passages[len(l.Passages)-1].Ordinal) + 1
		places, left, err := a.read(ctx, playbookRule, l.Passages)
		if err != nil {
			return job.Plain("reading for the rule", err)
		}
		if who, _, err = a.Base.Open(ctx, run); err != nil {
			return err
		}
		if err := a.Base.Save(ctx, who, "saving what the contract says", func(tx pgx.Tx) error {
			for i, p := range places {
				if _, err := tx.Exec(ctx, `INSERT INTO agents.contract_quotes (rule_id,number,firm_id,matter_id,review_id,quote,passage_id,page) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`,
					id, from*100+i+1, who.FirmID(), matter, playbookRule.review, p.quote, p.passage.Id, p.passage.Page); err != nil {
					return err
				}
			}
			_, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET read_to=$2, left_out=left_out+$3 WHERE id=$1 AND status='reading'`, id, next, left)
			return err
		}); err != nil {
			return err
		}
		if from = next; len(l.Passages) < batch {
			break
		}
	}
	return a.judge(ctx, run, matter, playbookRule)
}

type place struct {
	passage *spb.Passage
	quote   string
}

func label(passages []*spb.Passage) (given map[string]string, sources []*mpb.Source, at map[string]*spb.Passage) {
	given, at = map[string]string{}, map[string]*spb.Passage{}
	for i, p := range passages {
		l := fmt.Sprintf("S%d", i+1)
		given[l], at[l] = p.Text, p
		sources = append(sources, &mpb.Source{Id: l, Text: "(Document from the case)\n" + p.Text, PassageId: p.Id})
	}
	return given, sources, at
}

func plain(label string) string {
	return strings.Trim(strings.ToUpper(strings.TrimSpace(label)), "[]()")
}

const readSchema = `{"type":"object","properties":{"places":{"type":"array","maxItems":10,"items":{"type":"object","properties":{"source":{"type":"string"},"quote":{"type":"string"}},"required":["source","quote"]}}},"required":["places"]}`

func (a *Activities) read(ctx context.Context, r rule, passages []*spb.Passage) (out []place, left int, err error) {
	_, sources, at := label(passages)
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Job, a.Recipe.Read, sources, "Topic: "+r.topic+"\nIt covers, for example: "+r.want, readSchema)
	if err != nil {
		return nil, 0, err
	}
	var reply struct {
		Places []struct{ Source, Quote string }
	}
	if json.Unmarshal([]byte(raw), &reply) != nil {
		// Passing over a reply we cannot read could make a clause look missing.
		return nil, 0, errors.New("the reply could not be read")
	}
	for _, x := range reply.Places {
		p := at[plain(x.Source)]
		q := strings.TrimSpace(x.Quote)
		if p == nil || len(strings.Fields(q)) < 3 || !quote.In(p.Text, q) || doubt.Ordered(p.Text, q) {
			left++
			continue
		}
		if !slices.ContainsFunc(out, func(o place) bool { return o.quote == q }) {
			out = append(out, place{p, q})
		}
	}
	return out, left, nil
}

const judgeSchema = `{"type":"object","properties":{"result":{"type":"string","enum":["fits","fallback","differs","unclear"]},"reason":{"type":"string"},"source":{"type":"string"},"quote":{"type":"string"}},"required":["result","reason","source","quote"]}`

const changeSchema = `{"type":"object","properties":{"old":{"type":"string"},"new":{"type":"string"}},"required":["old","new"]}`

// result is what our code lets stand.
type result struct {
	status, reason, note string
	fallback             bool
	passage              *spb.Passage // what it rests on
	quote                string
	old, new             string // a proposed edit, when new is set
}

func (a *Activities) judge(ctx context.Context, run string, matter uuid.UUID, playbookRule rule) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	var ids, quotes []string
	left := 0
	if err := a.Base.Save(ctx, who, "reading what was found", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT left_out FROM agents.contract_rules WHERE id=$1`, playbookRule.id).Scan(&left); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT passage_id::text FROM agents.contract_quotes WHERE rule_id=$1 GROUP BY 1 ORDER BY min(number)`, playbookRule.id)
		if err != nil {
			return err
		}
		if ids, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT quote FROM agents.contract_quotes WHERE rule_id=$1 ORDER BY number`, playbookRule.id); err != nil {
			return err
		}
		quotes, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	}); err != nil {
		return err
	}
	var out result
	switch most := a.Recipe.Limits.Sources; {
	case len(ids) == 0 && playbookRule.unread != "":
		out = result{status: "unclear", note: "Nothing was found, but these pages could not be read: " + playbookRule.unread + "."}
	case len(ids) == 0 && left > 0:
		// Something was pointed at and did not hold up. That is not "missing".
		out = result{status: "unclear", note: "Something was found, but its words did not match the contract. Look for it yourself."}
	case len(ids) == 0:
		out = result{status: "missing", reason: "The contract says nothing about this.", new: playbookRule.clause}
	case len(ids) > most:
		out = result{status: "unclear", note: fmt.Sprintf("The contract deals with this in %d places, too many to judge together.", len(ids))}
	default:
		passages := []*spb.Passage{}
		for _, id := range ids {
			c, err := a.Files.GetContext(authz.Pass(ctx, who), &spb.GetContextRequest{Id: id})
			if err != nil {
				return job.Plain("opening a place in the contract", err)
			}
			for _, p := range c.Passages {
				if p.Id == id {
					passages = append(passages, p)
				}
			}
		}
		if out, err = a.compare(ctx, playbookRule, passages, quotes); err != nil {
			return job.Plain("judging the rule", err)
		}
		if out.status == "fits" {
			if out, err = a.stands(ctx, run, playbookRule, out); err != nil {
				return job.Plain("looking for a clause that changes this one", err)
			}
		}
	}
	if who, _, err = a.Base.Open(ctx, run); err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "saving the result", func(tx pgx.Tx) error {
		// Only while it is still ours: a stop that came first wins.
		n, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET status=$3, reason=$4, note=$5, within_fallback=$6 WHERE id=$1 AND run_id=$2 AND status='reading'`, playbookRule.id, run, out.status, out.reason, out.note, out.fallback)
		if err != nil || n.RowsAffected() == 0 {
			return err
		}
		if out.quote != "" {
			// Often it is one of the places found already; then that one decides.
			n, err := tx.Exec(ctx, `UPDATE agents.contract_quotes SET decides=true WHERE rule_id=$1 AND number=(SELECT min(number) FROM agents.contract_quotes WHERE rule_id=$1 AND quote=$2)`, playbookRule.id, out.quote)
			if err != nil {
				return err
			}
			if n.RowsAffected() > 0 {
				out.quote = ""
			}
		}
		if out.quote != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO agents.contract_quotes (rule_id,number,firm_id,matter_id,review_id,quote,passage_id,page,decides) VALUES ($1,0,$2,$3,$4,$5,$6,$7,true) ON CONFLICT DO NOTHING`,
				playbookRule.id, who.FirmID(), matter, playbookRule.review, out.quote, out.passage.Id, out.passage.Page); err != nil {
				return err
			}
		}
		if out.new == "" {
			return nil
		}
		var at *string
		var page *int32
		if out.old != "" {
			at, page = &out.passage.Id, &out.passage.Page
		}
		_, err = tx.Exec(ctx, `INSERT INTO agents.contract_edits (id,firm_id,matter_id,review_id,rule_id,old_text,new_text,passage_id,page) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (rule_id) DO NOTHING`,
			uuid.New(), who.FirmID(), matter, playbookRule.review, playbookRule.id, out.old, out.new, at, page)
		return err
	})
}

// stands reads the whole contract once more, with plain code, before "fits" may
// stand: a clause can give what we want while a later one takes it back.
func (a *Activities) stands(ctx context.Context, run string, r rule, out result) (result, error) {
	about := doubt.About(r.topic)
	for from := 0; ; {
		who, _, err := a.Base.Open(ctx, run) // the identity lasts one minute
		if err != nil {
			return out, err
		}
		l, err := a.Files.ListPassages(authz.Pass(ctx, who), &spb.ListPassagesRequest{FileId: r.document, FromOrdinal: int32(from), Limit: 50})
		if err != nil {
			return out, err
		}
		for _, p := range l.Passages {
			if s := doubt.Undone(about, out.passage.Text, out.quote, p.Text); s != "" {
				if x := []rune(s); len(x) > 200 {
					s = string(x[:200]) + "…"
				}
				out.status, out.reason, out.fallback = "unclear", "", false
				out.note = "The contract gives what we want here, but another place may take it back: “" + s + "”. Read both."
				return out, nil
			}
		}
		if len(l.Passages) < 50 {
			break
		}
		from = int(l.Passages[len(l.Passages)-1].Ordinal) + 1
	}
	if !doubt.Speaks(about, out.reason, out.reason) {
		out.reason = "" // it was proved from the clause, but the model's words speak of something else
	}
	return out, nil
}

// compare asks for a result and keeps it only when its quote is in the contract,
// on this topic, and the quote's passage supports the reason. "Differs" may stand
// without its reason, because it only sends a lawyer to the clause. "Fits" never
// may, and needs one proof more: the playbook's own demand is checked against the
// contract, because a wrong "fits" is the one mistake nobody would look for.
func (a *Activities) compare(ctx context.Context, playbookRule rule, passages []*spb.Passage, found []string) (result, error) {
	unproved := result{status: "unclear", note: "The contract deals with this, but the result could not be proved from its words."}
	if len(passages) == 0 {
		return unproved, nil
	}
	given, sources, at := label(passages)
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Judge, a.Recipe.Compare, sources, playbookRule.words(), judgeSchema)
	if err != nil {
		return result{}, err
	}
	var x struct{ Result, Reason, Source, Quote string }
	if json.Unmarshal([]byte(raw), &x) != nil || !slices.Contains([]string{"fits", "fallback", "differs"}, x.Result) {
		return unproved, nil
	}
	source, reason := plain(x.Source), strings.TrimSpace(verifier.WithoutLabels(x.Reason, given))
	if len([]rune(reason)) > 600 || len(strings.Fields(x.Quote)) < 3 {
		return unproved, nil
	}
	why, err := verifier.Check(ctx, verifier.Paragraph{Text: reason, Sources: []string{source}, Quote: x.Quote, Named: []string{playbookRule.words()}}, given, writer.Support(a.Models, "What does the contract provide about this: "+playbookRule.topic+"?", sources))
	if err != nil {
		return result{}, err
	}
	out := result{status: x.Result, reason: reason, passage: at[source], quote: strings.TrimSpace(x.Quote)}
	if out.passage == nil || !quote.In(out.passage.Text, out.quote) || !slices.ContainsFunc(found, func(f string) bool { return touch(out.passage.Text, f, out.quote) }) {
		return unproved, nil
	}
	if why != verifier.OK {
		if x.Result != "differs" {
			return unproved, nil
		}
		out.reason, out.note = "", "The AI found a difference here but gave no explanation that holds up. Read the clause."
	}
	if x.Result != "differs" {
		demand := playbookRule.want
		if x.Result == "fallback" {
			demand, out.status, out.fallback = playbookRule.fallback, "fits", true
		}
		if demand == "" {
			return unproved, nil
		}
		v, err := writer.Support(a.Models, "Does this clause give what is demanded: "+playbookRule.topic+"?", []*mpb.Source{{Id: source, Text: "(Document from the case)\n" + out.quote, PassageId: out.passage.Id}})(ctx, demand, map[string]string{source: out.quote})
		if ctx.Err() != nil {
			return result{}, ctx.Err()
		}
		if err != nil || !v.Supported {
			return unproved, nil
		}
		return out, nil
	}
	err = a.change(ctx, playbookRule, &out, sources[slices.IndexFunc(sources, func(m *mpb.Source) bool { return m.Id == source })])
	return out, err
}

// change proposes one edit, when a safe one is to be had. The firm's approved
// wording replaces a whole clause; only otherwise does a model write the words.
func (a *Activities) change(ctx context.Context, r rule, out *result, source *mpb.Source) error {
	text := out.passage.Text
	if r.clause != "" && out.quote != r.clause && sentence(text, out.quote) {
		out.old, out.new = out.quote, r.clause
		return nil
	}
	ask := r.words() + "\nThe contract says: " + out.quote
	if r.clause != "" {
		ask += "\nThe firm's wording: " + r.clause
	}
	raw, err := writer.Ask(ctx, a.Models, a.Recipe.Judge, a.Recipe.Change, []*mpb.Source{source}, ask, changeSchema)
	if err != nil {
		return err
	}
	var x struct{ Old, New string }
	_ = json.Unmarshal([]byte(raw), &x) // a reply we cannot read proposes nothing
	if old, new := strings.TrimSpace(x.Old), strings.TrimSpace(x.New); sound(r, text, old, new) {
		out.old, out.new = old, new
		return nil
	}
	out.note = strings.TrimSpace(out.note + " No safe change could be proposed. Write it yourself.")
	return nil
}

// touch says whether two quotes share words of the same place in a passage.
func touch(passage, a, b string) bool {
	if quote.In(a, b) || quote.In(b, a) {
		return true
	}
	i, j := strings.Index(passage, a), strings.Index(passage, b)
	return i >= 0 && j >= 0 && i < j+len(b) && j < i+len(a)
}

// sentence says whether the words are whole sentences that stand in the passage
// once, so that taking them out leaves no broken one behind.
func sentence(passage, words string) bool {
	if strings.Count(passage, words) != 1 || !strings.HasSuffix(words, ".") {
		return false
	}
	before, after, _ := strings.Cut(passage, words)
	before = strings.TrimRight(before, " \t")
	return (before == "" || strings.ContainsAny(before[len(before)-1:], ".;:)\n")) && (after == "" || strings.ContainsAny(after[:1], " \t\n"))
}

// sound says whether an edit may be shown: its old words stand in the passage
// exactly once, it changes something, and it brings in no figure, case or gap
// from nowhere.
func sound(r rule, passage, old, new string) bool {
	return old != "" && new != "" && old != new && len([]rune(new)) <= 5000 && strings.Count(passage, old) == 1 &&
		!strings.Contains(new, "[[") && !strings.ContainsFunc(new, func(c rune) bool { return c < ' ' && c != '\n' }) &&
		(!strings.HasSuffix(new, ".") || sentence(passage, old)) && (verifier.MayStand(new) || new == r.clause) && quote.Figures(new, old, r.want, r.fallback, r.clause)
}

// Failed records that a rule could not be checked.
func (a *Activities) Failed(ctx context.Context, run, id string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	return a.Base.Save(ctx, who, "recording the failure", func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET status='failed', note='This rule could not be checked. Try again.' WHERE id=$1 AND run_id=$2 AND status IN ('queued','reading')`, id, run)
		return err
	})
}

// Finish closes the run and gives back the person's identity.
func (a *Activities) Finish(ctx context.Context, run, status string) error {
	who, _, err := a.Base.Open(ctx, run)
	if err != nil {
		return err
	}
	if err := a.Base.Save(ctx, who, "finishing the review", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE agents.contract_rules SET status='stopped' WHERE run_id=$1 AND status IN ('queued','reading')`, run); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE agents.contract_runs SET status=$2, finished_at=clock_timestamp() WHERE id=$1 AND status='working'`, run, status)
		return err
	}); err != nil {
		return err
	}
	_, err = a.Base.Work.EndWork(ctx, &corepb.EndWorkRequest{WorkId: run})
	return job.Plain("ending the work", err)
}

// Abandon ends the run when the person can no longer edit the matter.
func (a *Activities) Abandon(ctx context.Context, run string) error {
	id, err := uuid.Parse(run)
	if err != nil {
		return errors.New("the run has no ID")
	}
	return job.Plain("stopping the review", a.Base.DB.BeforeSignIn(ctx, func(tx pgx.Tx) error {
		return job.Stop(ctx, tx, id,
			`UPDATE agents.contract_rules SET status = 'stopped' WHERE run_id = $1 AND status IN ('queued', 'reading')`,
			`UPDATE agents.contract_runs SET status = 'stopped' WHERE id = $1 AND status = 'working'`)
	}))
}
