package runs

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

var gone = temporal.NewNonRetryableApplicationError("stopped", noAccess, nil)

func TestRunEndings(t *testing.T) {
	for name, c := range map[string]struct {
		ask       bool
		signal    string
		find      error
		ends      string // the status saved, "abandoned", or "" when neither
		plan      error
		partsRead int
	}{
		"small job":                 {ends: "finished", partsRead: 3},
		"approved":                  {ask: true, signal: Go, ends: "finished", partsRead: 3},
		"not approved":              {ask: true, signal: Stop, ends: "stopped"},
		"nobody answers for a week": {ask: true, ends: "stopped"},
		"unknown answer, then none": {ask: true, signal: "maybe", ends: "stopped"},
		"a document fails":          {find: temporal.NewNonRetryableApplicationError("x", "Other", nil), ends: "finished", partsRead: 3},
		"access lost":               {find: gone, ends: "abandoned", partsRead: -1},
		"access lost before a plan": {plan: gone, ends: "abandoned"},
		"nothing to read":           {plan: temporal.NewNonRetryableApplicationError("refused", refused, nil), ends: ""},
	} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterWorkflowWithOptions(RunPart, workflow.RegisterOptions{Name: PartName})
		env.RegisterActivity(&Activities{})
		ended := ""
		var read atomic.Int32 // documents are read side by side
		env.OnActivity("Plan", mock.Anything, "r").Return(Plan{Parts: []string{"a", "b", "c"}, Ask: c.ask, Parallel: 2}, c.plan)
		env.OnActivity("Working", mock.Anything, "r").Return(nil).Maybe()
		env.OnActivity("FindDates", mock.Anything, "r", mock.Anything).Return(func(context.Context, string, string) error { read.Add(1); return c.find }).Maybe()
		env.OnActivity("SortDates", mock.Anything, "r", mock.Anything).Return("", nil).Maybe()
		env.OnActivity("ClosePart", mock.Anything, "r", mock.Anything, mock.Anything, mock.Anything).Return(nil).Maybe()
		env.OnActivity("Finish", mock.Anything, "r", mock.Anything).Return(func(_ context.Context, _, s string) error { ended = s; return nil }).Maybe()
		env.OnActivity("Abandon", mock.Anything, "r").Return(func(context.Context, string) error { ended = "abandoned"; return nil }).Maybe()
		if c.signal != "" {
			env.RegisterDelayedCallback(func() { env.SignalWorkflow(Decide, c.signal) }, time.Hour)
		}
		env.ExecuteWorkflow(RunRecipe, "r")
		if !env.IsWorkflowCompleted() || env.GetWorkflowError() != nil || ended != c.ends || c.partsRead >= 0 && int(read.Load()) != c.partsRead {
			t.Errorf("%s: completed %v, error %v, ended %q after %d documents, want %q after %d", name, env.IsWorkflowCompleted(), env.GetWorkflowError(), ended, read.Load(), c.ends, c.partsRead)
		}
	}
}

func TestStoppingKeepsWhatWasDone(t *testing.T) {
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivity(&Activities{})
	var read []string
	// Each document takes an hour here, and the lawyer stops after 90 minutes.
	env.RegisterWorkflowWithOptions(func(ctx workflow.Context, _, part string) error {
		if err := workflow.Sleep(ctx, time.Hour); err != nil {
			return err
		}
		read = append(read, part)
		return nil
	}, workflow.RegisterOptions{Name: PartName})
	ended := ""
	env.OnActivity("Plan", mock.Anything, "r").Return(Plan{Parts: []string{"a", "b", "c", "d"}, Parallel: 1}, nil)
	env.OnActivity("Finish", mock.Anything, "r", mock.Anything).Return(func(_ context.Context, _, s string) error { ended = s; return nil })
	env.RegisterDelayedCallback(func() { env.SignalWorkflow(Decide, Stop) }, 90*time.Minute)
	env.ExecuteWorkflow(RunRecipe, "r")
	if env.GetWorkflowError() != nil || ended != "stopped" || !slices.Equal(read, []string{"a"}) {
		t.Errorf("error %v, ended %q, read %v", env.GetWorkflowError(), ended, read)
	}
}

func TestPartEndings(t *testing.T) {
	for name, c := range map[string]struct {
		find, sort error
		note       string
		want       string
	}{
		"all good":         {want: "done "},
		"limit reached":    {note: "limit", want: "partial limit"},
		"model keeps down": {sort: errors.New("down"), want: "partial not_sorted"},
		"cannot be read":   {find: errors.New("down"), want: "failed "},
		"access lost":      {sort: gone, want: ""},
	} {
		var suite testsuite.WorkflowTestSuite
		env := suite.NewTestWorkflowEnvironment()
		env.RegisterActivity(&Activities{})
		got := ""
		env.OnActivity("FindDates", mock.Anything, "r", "p").Return(c.find)
		env.OnActivity("SortDates", mock.Anything, "r", "p").Return(c.note, c.sort).Maybe()
		env.OnActivity("ClosePart", mock.Anything, "r", "p", mock.Anything, mock.Anything).Return(func(_ context.Context, _, _, state, note string) error { got = state + " " + note; return nil }).Maybe()
		env.ExecuteWorkflow(RunPart, "r", "p")
		if got != c.want || (env.GetWorkflowError() != nil) != strings.Contains(name, "access") {
			t.Errorf("%s: got %q and %v, want %q", name, got, env.GetWorkflowError(), c.want)
		}
	}
}
