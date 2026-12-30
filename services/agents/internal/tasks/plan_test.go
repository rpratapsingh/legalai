package tasks

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.temporal.io/sdk/testsuite"

	"legalai.local/legalai/recipes"
)

// decide plays the lawyer on the plan of one round.
func (w *world) decide(env *testsuite.TestWorkflowEnvironment, after time.Duration, round int, how, text string) {
	env.RegisterDelayedCallback(func() {
		if now, _ := w.saw(); now != "waiting" {
			w.t.Errorf("state %s while the plan waits", now)
		}
		if len(w.told) > 0 {
			w.t.Error("work began before the plan was approved")
		}
		w.sql(`UPDATE agents.steps SET status='done', result=$3 WHERE task_id=$1 AND turn=-1 AND position=$2`, w.task, round, how)
		w.sql(`UPDATE agents.tasks SET events=events+1, status='working' WHERE id=$1`, w.task)
		w.sql(`INSERT INTO agents.events (task_id,number,firm_id,matter_id,key,kind,data) SELECT id, events, firm_id, matter_id, $2, 'plan_decision', jsonb_build_object('planDecision', jsonb_strip_nulls(jsonb_build_object('how',$3::text,'text',nullif($4::text,'')))) FROM agents.tasks WHERE id=$1`, w.task, "plan_decision:"+how, how, text)
		env.SignalWorkflow(Signal, Replied)
	}, after)
}

func (w *world) one(q string) (out string) {
	w.t.Helper()
	if err := w.admin.QueryRow(w.t.Context(), q, w.task).Scan(&out); err != nil {
		w.t.Fatal(err)
	}
	return out
}

func TestNothingStartsBeforeThePlanIsApproved(t *testing.T) {
	w := setup(t)
	w.planFirst = true
	w.say = []string{`search_files {"query":"x"}`}
	w.plans = []string{`{"steps":["Read the notice.","See Alpha v. Beta."],"assumptions":["The client drew the cheque."]}`, `{"steps":["Read the bank memo first."],"assumptions":["The memo is complete."]}`}
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) {
		w.decide(env, time.Hour, 0, Change, "Begin with the bank memo.")
		w.decide(env, 30*time.Hour, 1, Approve, "")
	})
	want(t, state+"\n"+seen, "answered\nproposed_plan\nplan_decision:change\nproposed_plan\nplan_decision:approve\nplan\nstep:running search_files\nstep:done search_files\nsecond_reading:done 1 0 0\nparagraph:It bounced for want of funds.")
	if got := w.one(`SELECT data->'proposedPlan'->>'steps' FROM agents.events WHERE task_id=$1 AND kind='proposed_plan' ORDER BY number LIMIT 1`); got != `["Read the notice."]` {
		t.Errorf("a case the model named is on the plan: %s", got)
	}
	if got := w.asked["plan"]; len(got) != 2 || !strings.Contains(got[1], "You proposed this plan:\n- Read the notice.") || !strings.Contains(got[1], "Begin with the bank memo.") || !strings.Contains(got[0], "notice.pdf, 1 page") || strings.Contains(got[0], secret) {
		t.Errorf("the planner was told %q", got)
	}
	if first := w.told[0].Turns[0].Blocks[0].GetText(); !strings.Contains(first, "The lawyer approved this plan") || !strings.Contains(first, "Read the bank memo first.") || strings.Contains(first, "Read the notice.") {
		t.Errorf("the agent was told %q", first)
	}
	if second := w.asked["second"][0]; !strings.Contains(second, "The memo is complete.") || !strings.Contains(second, "The lawyer changed the plan: Begin with the bank memo.") {
		t.Errorf("the second reader was told %q", second)
	}
}

func TestARejectedPlanDoesNothing(t *testing.T) {
	w := setup(t)
	w.planFirst = true
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) { w.decide(env, time.Minute, 0, Reject, "") })
	if state != "stopped" || seen != "proposed_plan\nplan_decision:reject" || !w.ended || len(w.told)+w.searches > 0 {
		t.Errorf("%s, identity given back %v:\n%s", state, w.ended, seen)
	}
	// Both replies were of no use, so the lawyer saw what the recipe does anyway.
	if got := w.one(`SELECT data->'proposedPlan'->'steps'->>0 FROM agents.events WHERE task_id=$1 AND kind='proposed_plan'`); got != "Look for the facts in the matter's files." {
		t.Errorf("the first step is %q", got)
	}
}

func TestNobodyDecidesForAWeek(t *testing.T) {
	w := setup(t)
	w.planFirst = true
	if state, _ := w.run(nil); state != "stopped" || !w.ended || len(w.told) > 0 {
		t.Errorf("state %s, identity given back %v", state, w.ended)
	}
}

func TestAPlanIsCheckedByOurCode(t *testing.T) {
	failed := `SELECT coalesce(string_agg(c->>'text', '|'), '') FROM agents.events e, jsonb_array_elements(e.data->'proposedPlan'->'checks') c WHERE e.task_id=$1 AND NOT (c->>'ok')::boolean`
	for name, c := range map[string]struct {
		change func(*world)
		want   string
	}{
		"all is well": {func(*world) {}, ""},
		"no room":     {func(w *world) { w.limited = true }, "The firm's monthly limit is used up."},
		"a file is gone": {func(w *world) {
			w.sql(`UPDATE agents.tasks SET file_ids=ARRAY[$2]::uuid[] WHERE id=$1`, w.task, uuid.New())
		}, "A file you chose can no longer be read. Ask again without it."},
		"an unknown tool": {func(w *world) { w.a.Recipes = with(w.a.Recipes, "send_email") }, "Looks only in sources that are switched on: this matter, the law library and the firm library. Nothing on the internet.|Sends nothing and changes nothing. What it proposes waits for you."},
	} {
		w := setup(t)
		w.planFirst = true
		c.change(w)
		w.run(nil)
		if got := w.one(failed); got != c.want {
			t.Errorf("%s: these checks failed: %q", name, got)
		}
	}
}

func with(all map[string]recipes.Agent, tool string) map[string]recipes.Agent {
	out := map[string]recipes.Agent{}
	for name, r := range all {
		r.Tools = append(append([]string{}, r.Tools...), tool)
		out[name] = r
	}
	return out
}

func TestEveryToolWasJudged(t *testing.T) {
	for name := range tools {
		if effects[name] == "" {
			t.Errorf("say in effects what %s can do", name)
		}
	}
}

func TestTimeSpentWaitingDoesNotCount(t *testing.T) {
	w := setup(t)
	w.say = []string{`search_files {"query":"x"}`}
	w.sql(`UPDATE agents.tasks SET created_at=now()-interval '3 days', waited=interval '71 hours 50 minutes' WHERE id=$1`, w.task)
	if state, _ := w.run(nil); state != "answered" || len(w.told) != 2 {
		t.Errorf("%s after %d turns", state, len(w.told))
	}
}

func finding(paragraph, problem, source, quoted, better string) string {
	return `{"findings":[{"paragraph":` + paragraph + `,"problem":"` + problem + `","source":"` + source + `","quote":"` + quoted + `","better":` + better + `}]}`
}

func TestTheSecondReaderComesFirst(t *testing.T) {
	nothing := `{"text":"","sources":[],"quote":""}`
	for name, c := range map[string]struct{ reply, state, last string }{
		"repairs":           {finding("1", "overstated", "S1", "returned unpaid for want of funds", para("It came back unpaid.", "S1", "returned unpaid for want of funds")), "answered", "second_reading:done 1 1 0\nparagraph:It came back unpaid."},
		"removes":           {finding("1", "contradicted", "S1", "returned unpaid for want of funds", nothing), "nothing_found", "second_reading:done 1 0 1"},
		"a bad repair":      {finding("1", "contradicted", "S1", "returned unpaid for want of funds", para("It came back.", "S1", "words that are not there at all")), "nothing_found", "second_reading:done 1 0 1"},
		"shows no proof":    {finding("1", "contradicted", "S1", "the bank had closed the account", nothing), "answered", "second_reading:done 1 0 0\nparagraph:It bounced for want of funds."},
		"minds a firm rule": {finding("1", "breaks_rule", "", "", nothing), "answered", "second_reading:done 1 0 0\nparagraph:It bounced for want of funds."},
		"is of no use":      {"I like it.", "answered", "second_reading:failed 0 0 0\nparagraph:It bounced for want of funds."},
	} {
		w := setup(t)
		w.say, w.findings = []string{`search_files {"query":"x"}`}, []string{c.reply}
		if state, seen := w.run(nil); state != c.state || !strings.HasSuffix(seen, "step:done search_files\n"+c.last) {
			t.Errorf("%s: %s\n%s", name, state, seen)
		}
	}
}

func TestACounterviewArguesTheOtherSide(t *testing.T) {
	quoted := "returned unpaid for want of funds"
	argue := func(text, strength, reply string) string {
		p := para(text, "S1", quoted)
		return p[:len(p)-1] + `,"strength":"` + strength + `","reply":` + reply + `}`
	}
	w := setup(t)
	w.sql(`UPDATE agents.tasks SET recipe='counterview' WHERE id=$1`, w.task)
	w.say = []string{`search_files {"query":"x"}`}
	w.points = []string{`{"points":[` + argue("The bank was never at fault.", "strong", para("The memo says why.", "S1", quoted)) + `,` +
		argue("The notice was late.", "weak", para("It was on time.", "S1", "words that are not there at all")) + `,` +
		argue("See Alpha v. Beta.", "strong", para("No.", "S1", quoted)) + `]}`}
	state, seen := w.run(nil)
	want(t, state+"\n"+seen, "answered\nstep:running search_files\nstep:done search_files\nsecond_reading:done 3 0 0\ncounterpoint:The bank was never at fault.:fair:The memo says why.\ncounterpoint:The notice was late.:weak:no reply")
	for _, said := range []string{w.told[0].Turns[0].Blocks[0].GetText(), w.asked["points"][0]} {
		if !strings.Contains(said, "We act for Asha Mills (complainant). The other side is Rao Traders.") {
			t.Errorf("it was not told whom we act for: %q", said)
		}
	}
	if n := w.one(`SELECT removed::text FROM agents.tasks WHERE id=$1`); n != "2" {
		t.Errorf("%s were removed", n)
	}
}

// The job is told a moment before the decision is saved, and also when saving it failed.
func TestToldWithoutADecisionThePlanStillWaits(t *testing.T) {
	w := setup(t)
	w.planFirst = true
	w.say = []string{`search_files {"query":"x"}`}
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(Signal, Replied) }, time.Hour)
		w.decide(env, 5*time.Hour, 0, Approve, "")
	})
	if state != "answered" || !strings.HasPrefix(seen, "proposed_plan\nplan_decision:approve\nplan\n") {
		t.Errorf("%s:\n%s", state, seen)
	}
}

func TestOneQuestionAtATime(t *testing.T) {
	w := setup(t)
	w.say = []string{`ask_lawyer {"question":"By post?"} | ask_lawyer {"question":"By hand?"}`, `search_files {"query":"x"}`}
	state, seen := w.run(func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() {
			w.sql(`UPDATE agents.steps SET status='done', result='Yes' WHERE task_id=$1 AND status='waiting'`, w.task)
			w.sql(`UPDATE agents.tasks SET status='working', waiting_since=NULL WHERE id=$1`, w.task)
			env.SignalWorkflow(Signal, Replied)
		}, time.Hour)
	})
	if state != "answered" || strings.Count(seen, "question:") != 1 || !strings.Contains(w.results(), "Another question waits") {
		t.Errorf("%s:\n%s\n%s", state, seen, w.results())
	}
}
