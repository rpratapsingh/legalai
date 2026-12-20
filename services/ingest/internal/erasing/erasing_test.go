package erasing

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

// place is what is left in each service, as the real ones would answer.
type place struct {
	started        bool
	work           int64
	stored         Found
	stubborn       int // rounds in which something stays
	crash          int // calls that fail first
	counted, ended int
	saved          [3]int64
	order          []string
}

func (p *place) run(t *testing.T) error {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflowWithOptions(Erase, workflow.RegisterOptions{Name: WorkflowName})
	name := func(n string) activity.RegisterOptions { return activity.RegisterOptions{Name: n} }
	fail := func() error {
		if p.crash > 0 {
			p.crash--
			return errors.New("the service went away")
		}
		return nil
	}
	env.RegisterActivityWithOptions(func(context.Context, string) (bool, error) { return p.started, nil }, name(Prefix+"Start"))
	env.RegisterActivityWithOptions(func(_ context.Context, _ string, w int64, f Found) error {
		p.counted++
		p.saved = [3]int64{w, f.Passages, f.Stored}
		return nil
	}, name(Prefix+"Count"))
	env.RegisterActivityWithOptions(func(context.Context, string) error { p.ended++; return nil }, name(Prefix+"Finish"))
	env.RegisterActivityWithOptions(func(_ context.Context, _ string, countOnly bool) (int64, error) {
		if err := fail(); err != nil {
			return 0, err
		}
		n := p.work
		if !countOnly {
			p.order = append(p.order, "work")
			if p.stubborn > 0 {
				p.stubborn--
			} else {
				p.work = 0
			}
		}
		return n, nil
	}, name(EraseWork))
	env.RegisterActivityWithOptions(func(_ context.Context, _ string, countOnly bool) (Found, error) {
		if err := fail(); err != nil {
			return Found{}, err
		}
		f := p.stored
		if !countOnly {
			p.order = append(p.order, "stored")
			p.stored = Found{}
		}
		return f, nil
	}, name(Prefix+"EraseStored"))
	env.ExecuteWorkflow(WorkflowName, "00000000-0000-4000-8000-000000000001")
	if !env.IsWorkflowCompleted() {
		t.Fatal("it never ended")
	}
	return env.GetWorkflowError()
}

func TestErasingCountsFirstAndEndsOnlyWhenNothingIsLeft(t *testing.T) {
	p := &place{started: true, work: 12, stored: Found{7, 4}, stubborn: 2, crash: 3}
	if err := p.run(t); err != nil || p.ended != 1 || p.counted != 1 || p.saved != [3]int64{12, 7, 4} {
		t.Errorf("ended %d times, saved %v, %v", p.ended, p.saved, err)
	}
	// The passages are needed to find what quotes them, so they go last.
	if len(p.order) != 4 || p.order[2] != "work" || p.order[3] != "stored" {
		t.Errorf("erased in this order: %v", p.order)
	}
}

func TestErasingNeverClaimsToBeDone(t *testing.T) {
	p := &place{started: true, work: 1, stubborn: 99}
	if err := p.run(t); err == nil || p.ended != 0 {
		t.Errorf("something was left, but it ended %d times, %v", p.ended, err)
	}
}

func TestNothingHappensToWhatIsHeldOrRestored(t *testing.T) {
	p := &place{work: 5, stored: Found{5, 5}}
	if err := p.run(t); err != nil || p.counted+p.ended+len(p.order) != 0 || p.work != 5 {
		t.Errorf("it was touched: %+v, %v", p, err)
	}
}

func TestOneRunForEachThatIsDue(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	env := s.NewTestWorkflowEnvironment()
	var a *Activities
	env.RegisterActivityWithOptions(a, activity.RegisterOptions{Name: Prefix})
	env.RegisterWorkflowWithOptions(Erase, workflow.RegisterOptions{Name: WorkflowName})
	env.OnActivity(Prefix+"Due", mock.Anything).Return([]string{"a", "b"}, nil)
	env.OnWorkflow(WorkflowName, mock.Anything, "a").Return(errors.New("broken")).Once() // one that fails does not stop the next
	env.OnWorkflow(WorkflowName, mock.Anything, "b").Return(nil).Once()
	env.ExecuteWorkflow(EraseDue)
	if err := env.GetWorkflowError(); err != nil {
		t.Error(err)
	}
	env.AssertExpectations(t)
}
