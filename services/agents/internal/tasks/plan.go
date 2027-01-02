package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/activity"
	"google.golang.org/grpc/codes"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/libs/go/verifier"
	"legalai.local/legalai/libs/go/writer"
	"legalai.local/legalai/services/agents/internal/job"
)

// What a lawyer decides about a plan.
const (
	Approve = "approve"
	Change  = "change"
	Reject  = "reject"
)

const (
	planTool = "propose_plan" // the step that waits for the decision; no model can call it
	planTurn = -1             // before the first turn of the model
	mostPlan = 10             // plans one task may show
)

// Plan is what the lawyer approves. The checks are ours; the steps and assumptions
// are the model's words and the rules are the firm's.
type Plan struct {
	ID          string      `json:"id"`
	Steps       []string    `json:"steps"`
	Assumptions []string    `json:"assumptions"`
	Checks      []PlanCheck `json:"checks"`
	Rules       []string    `json:"rules"`
	CanChange   bool        `json:"canChange"`
	// Searches are those it would send outside the firm. The lawyer sends each or not.
	Searches []PlannedSearch `json:"searches,omitempty"`
}

type PlanCheck struct {
	Text string `json:"text"`
	OK   bool   `json:"ok"`
}

// Passes says whether the work may start as planned.
func (p Plan) Passes() bool {
	return !slices.ContainsFunc(p.Checks, func(c PlanCheck) bool { return !c.OK })
}

const planRules = `You plan a piece of work for a lawyer in India, before any of it is done. Nothing starts until the lawyer approves the plan.
Give two to six short steps in plain words, in the order they would be done. Each step must be something the tools listed can do.
Give up to five assumptions: what you take for granted about the facts, the parties, the dates, the law that applies or what the lawyer wants, and that the lawyer may want to correct. Give none that the lawyer already said.
You have read nothing yet. Never say what a file contains, never name a case and never give a citation.`

const planSchema = `{"type":"object","properties":{"steps":{"type":"array","minItems":1,"maxItems":6,"items":{"type":"string"}},"assumptions":{"type":"array","maxItems":5,"items":{"type":"string"}}},"required":["steps","assumptions"]}`

// effects says what a tool can do. A plan's checks are made from it, and a tool that
// is not here fails them, so a new tool must be judged before it can run.
var effects = map[string]string{
	"list_files": "reads", "search_files": "reads", "read_file": "reads", "review_files": "reads", "list_dates": "reads", "related_files": "reads",
	"search_law": "reads", "read_judgment": "reads", "check_later_treatment": "reads", "map_section": "reads", "read_section": "reads",
	"search_library": "reads", "read_library_item": "reads",
	"update_plan": "shows", "ask_lawyer": "asks",
	"propose_problem": "proposes", "propose_fact": "proposes", "propose_table": "proposes", "propose_draft": "proposes", "propose_contract_review": "proposes",
}

// ProposePlan shows a plan and waits for the lawyer. Every round is one step.
func (a *Activities) ProposePlan(ctx context.Context, id string, round int) error {
	defer temporalx.KeepAlive(ctx)()
	agentTask, err := a.load(ctx, id)
	if err != nil {
		return err
	}
	asked, before := false, ""
	if err := a.save(ctx, agentTask.who, "reading the plan", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM agents.steps WHERE task_id=$1 AND turn=$2 AND position=$3)`, id, planTurn, round).Scan(&asked); err != nil {
			return err
		}
		before, err = plans(ctx, tx, id)
		return err
	}); err != nil || asked {
		return err
	}
	ready, err := a.Matters.ListReadyFiles(authz.Pass(ctx, agentTask.who), &corepb.ListReadyFilesRequest{MatterId: agentTask.matter.String()})
	if err != nil {
		return job.Plain("listing the files", err)
	}
	_, rules, err := a.wishes(ctx, agentTask.who)
	if err != nil {
		return err
	}
	made := Plan{ID: uuid.Must(uuid.NewV7()).String(), Rules: append([]string{}, rules...), CanChange: round+1 < mostPlan}
	outside := a.outsideSources(ctx, agentTask)
	said, err := a.drawUp(ctx, agentTask, ready.Files, before, outside)
	if err != nil {
		return err
	}
	made.Steps, made.Assumptions = said.Steps, said.Assumptions
	if made.Searches, err = a.searches(ctx, agentTask, round, outside, said.Searches); err != nil {
		return err
	}
	if made.Checks, err = a.planChecks(ctx, agentTask, ready.Files, len(made.Searches) > 0); err != nil {
		return err
	}
	return a.save(ctx, agentTask.who, "saving the plan", func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO agents.steps (id,firm_id,matter_id,task_id,turn,position,call_id,tool,input,status) VALUES ($1,$2,$3,$4,$5,$6,$7,$7,'{}','waiting')`,
			made.ID, agentTask.who.FirmID(), agentTask.matter, id, planTurn, round, planTool); err != nil {
			return err
		}
		if err := agentTask.show(ctx, tx, "proposed_plan:"+made.ID, "proposed_plan", map[string]any{"proposedPlan": made}); err != nil {
			return err
		}
		return wait(ctx, tx, id)
	})
}

// wait marks the task as waiting for a person, whose time is not counted.
func wait(ctx context.Context, tx pgx.Tx, task string) error {
	_, err := tx.Exec(ctx, `UPDATE agents.tasks SET status='waiting', waiting_since=clock_timestamp() WHERE id=$1 AND status='working'`, task)
	return err
}

// Resume marks the task as working again once nothing waits for a person any more.
func Resume(ctx context.Context, tx pgx.Tx, task uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE agents.tasks SET status='working', waited=waited+(clock_timestamp()-coalesce(waiting_since, clock_timestamp())), waiting_since=NULL
		WHERE id=$1 AND status='waiting' AND NOT EXISTS (SELECT 1 FROM agents.steps WHERE task_id=$1 AND status='waiting')`, task)
	return err
}

// drawn is what the model said its plan is.
type drawn struct {
	Steps, Assumptions []string
	Searches           []wantedSearch
}

// drawUp asks the model for a plan. When its reply is of no use twice, the lawyer sees
// what this recipe does anyway, so work never starts without a plan being approved.
func (a *Activities) drawUp(ctx context.Context, agentTask task, files []*corepb.ReadyFile, before string, outside []*corepb.OutsideSource) (drawn, error) {
	earlier, err := a.earlier(ctx, agentTask)
	if err != nil {
		return drawn{}, err
	}
	sides, err := a.sides(ctx, agentTask)
	if err != nil {
		return drawn{}, err
	}
	rules, schema := planRules, planSchema
	if len(outside) > 0 {
		rules, schema = planRules+searchRules, planSchemaWithSearches
	}
	var prompt strings.Builder
	prompt.WriteString(earlier + sides.Told() + "\n\nThe tools:\n")
	for _, name := range agentTask.recipe.Tools {
		if effects[name] == "reads" || effects[name] == "proposes" {
			prompt.WriteString("- " + tools[name].description + "\n")
		}
	}
	prompt.WriteString("\nThe matter's files, by name only:\n")
	listed := 0
	for _, f := range files {
		if len(agentTask.files) > 0 && !slices.Contains(agentTask.files, f.Id) {
			continue
		}
		if listed++; listed > 60 {
			prompt.WriteString("- and more\n")
			break
		}
		fmt.Fprintf(&prompt, "- %s, %s\n", f.Name, count(int(f.Pages), "page"))
	}
	prompt.WriteString(toldSources(outside) + "\nThe lawyer asks:\n" + agentTask.body + agentTask.runs() + agentTask.only() + before)
	for range 2 {
		reply, err := writer.Ask(ctx, a.Models, agentTask.recipe.Job, rules, nil, prompt.String(), schema)
		if err != nil {
			return drawn{}, job.Plain("planning", err)
		}
		var said drawn
		if json.Unmarshal([]byte(reply), &said) != nil {
			continue
		}
		if steps := lines(said.Steps, 6); len(steps) > 0 {
			return drawn{Steps: steps, Assumptions: lines(said.Assumptions, 5), Searches: said.Searches}, nil
		}
	}
	return drawn{Steps: slices.Clone(agentTask.recipe.Plan), Assumptions: []string{}}, nil
}

// lines keeps short plain sentences, without a case name or a citation.
func lines(all []string, most int) []string {
	out := []string{}
	for _, s := range all {
		if s = verifier.Note(s, nil, 200); s != "" && len(out) < most && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// planChecks holds the task against the rules that no plan and no firm can change.
func (a *Activities) planChecks(ctx context.Context, t task, files []*corepb.ReadyFile, outside bool) ([]PlanCheck, error) {
	reads := PlanCheck{"Reads only this matter's files. " + count(len(files), "file") + " can be read now.", true}
	if len(t.files) > 0 {
		reads = PlanCheck{"Reads only the " + count(len(t.files), "file") + " you chose.", true}
		if slices.ContainsFunc(t.files, func(id string) bool {
			return !slices.ContainsFunc(files, func(f *corepb.ReadyFile) bool { return f.Id == id })
		}) {
			reads = PlanCheck{"A file you chose can no longer be read. Ask again without it.", false}
		}
	}
	judged := !slices.ContainsFunc(t.recipe.Tools, func(name string) bool { return effects[name] == "" })
	limit := PlanCheck{"There is room in the firm's monthly limit.", true}
	if _, err := a.Matters.CheckLimit(authz.Pass(ctx, t.who), &corepb.CheckLimitRequest{}); code(err) == codes.ResourceExhausted {
		limit = PlanCheck{"The firm's monthly limit is used up.", false}
	} else if err != nil {
		return nil, job.Plain("reading the limit", err)
	}
	l := t.recipe.Limits
	changes, stands := "Sends nothing and changes nothing. What it proposes waits for you.", "Shows no point without a source you can open, and a second reader checks the whole answer."
	if t.writesDocument() {
		changes = "Sends nothing and changes nothing else. It writes one document that only you can open until you add it to the matter."
		stands = "Marks everything in the document that has no source, and a second reader checks the rest."
	}
	looks := "Looks only in sources that are switched on: this matter, the law library and the firm library. Nothing on the internet."
	if outside {
		looks = "Looks only in this matter, the law library and the firm library. Outside the firm go only the searches you tick, word for word as you see them."
		changes = strings.Replace(changes, "Sends nothing", "Sends nothing else", 1)
	}
	return []PlanCheck{
		reads,
		{looks, judged},
		{changes, judged},
		{fmt.Sprintf("Stops by itself after %d turns, %d lookups or %d minutes of work.", l.Turns, l.Calls, l.Minutes), l.Turns > 0 && l.Calls > 0 && l.Minutes > 0},
		{stands, true},
		limit,
	}, nil
}

// plans tells the model the plans it showed and what the lawyer wanted changed.
func plans(ctx context.Context, tx pgx.Tx, task string) (string, error) {
	rows, err := tx.Query(ctx, `SELECT kind, data FROM agents.events WHERE task_id=$1 AND kind IN ('proposed_plan','plan_decision') ORDER BY number`, task)
	if err != nil {
		return "", err
	}
	var kind string
	var raw []byte
	out := ""
	_, err = pgx.ForEachRow(rows, []any{&kind, &raw}, func() error {
		var e struct {
			ProposedPlan Plan `json:"proposedPlan"`
			PlanDecision struct{ Text string }
		}
		if err := json.Unmarshal(raw, &e); err != nil {
			return errors.New("a saved plan cannot be read")
		}
		if kind == "proposed_plan" {
			out += "\n\nYou proposed this plan:\n" + e.ProposedPlan.told()
			for i, s := range e.ProposedPlan.Searches {
				out += []string{"\nSearches outside the firm:", ""}[min(i, 1)] + "\n- " + s.Source + " " + s.Court + ": " + s.Words
			}
		} else {
			out += "\nThe lawyer wants it changed:\n" + e.PlanDecision.Text
		}
		return nil
	})
	return out, err
}

func (p Plan) told() string {
	out := "- " + strings.Join(p.Steps, "\n- ")
	if len(p.Assumptions) > 0 {
		out += "\nAssumptions:\n- " + strings.Join(p.Assumptions, "\n- ")
	}
	return out
}

// PlanDecided says what the lawyer decided, or nothing when no decision was saved. An approved plan becomes the list the
// lawyer watches while the work goes on.
func (a *Activities) PlanDecided(ctx context.Context, id string, round int) (how string, err error) {
	agentTask, err := a.load(ctx, id)
	if err != nil {
		return "", err
	}
	saved := true
	err = a.save(ctx, agentTask.who, "reading the decision", func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT result FROM agents.steps WHERE task_id=$1 AND turn=$2 AND position=$3 AND status='done'`, id, planTurn, round).Scan(&how); err != nil || how != Approve {
			saved = !errors.Is(err, pgx.ErrNoRows)
			if !saved {
				return nil
			}
			return err
		}
		plan, err := approved(ctx, tx, id)
		if err != nil {
			return err
		}
		shown := []Step{}
		for _, s := range plan.Steps {
			shown = append(shown, Step{Text: s, State: "todo"})
		}
		return agentTask.show(ctx, tx, "plan:approved", "plan", map[string]any{"plan": shown})
	})
	// The job is told just before the decision is saved. When it never was saved, the
	// plan still waits.
	if err == nil && !saved && activity.GetInfo(ctx).Attempt < 5 {
		return "", errors.New("the decision is not saved yet")
	}
	return how, err
}

// approved is the plan the lawyer agreed to. It is empty for a task without one.
func approved(ctx context.Context, tx pgx.Tx, task string) (Plan, error) {
	var e struct {
		ProposedPlan Plan `json:"proposedPlan"`
	}
	var raw []byte
	err := tx.QueryRow(ctx, `SELECT e.data FROM agents.steps s JOIN agents.events e ON e.task_id=s.task_id AND e.key='proposed_plan:'||s.id::text WHERE s.task_id=$1 AND s.tool=$2 AND s.status='done' AND s.result=$3`, task, planTool, Approve).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Plan{}, nil
	}
	if err != nil {
		return Plan{}, err
	}
	if json.Unmarshal(raw, &e) != nil {
		return Plan{}, errors.New("a saved plan cannot be read")
	}
	return e.ProposedPlan, nil
}

// sides says whom we act for, so work that argues does not argue for the wrong one.
func (a *Activities) sides(ctx context.Context, t task) (writer.Sides, error) {
	r, err := a.Matters.GetSides(authz.Pass(ctx, t.who), &corepb.GetSidesRequest{MatterId: t.matter.String()})
	if err != nil {
		return writer.Sides{}, job.Plain("reading the sides", err)
	}
	return writer.Sides{Client: r.Client, Ours: r.OurSide, Other: r.OpposingParty}, nil
}

// agreedPlan tells the model the plan it works to.
func agreedPlan(ctx context.Context, tx pgx.Tx, task string) (string, error) {
	plan, err := approved(ctx, tx, task)
	if err != nil || len(plan.Steps) == 0 {
		return "", err
	}
	return "\n\nThe lawyer approved this plan. Keep to it, and take the assumptions as given:\n" + plan.told(), nil
}

// ToolNames lists every name a step can rightly have: the tools, and the plan that waits.
func ToolNames() []string { return append(slices.Sorted(maps.Keys(tools)), planTool) }
