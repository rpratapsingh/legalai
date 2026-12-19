// Package runs carries out recipes. Temporal holds the order of steps and only
// IDs; what was found is in our own database, behind the project's access rules.
package runs

import (
	"errors"
	"time"

	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"legalai.local/legalai/libs/go/temporalx"
)

const (
	Queue        = "agents"
	WorkflowName = "RunRecipe"
	PartName     = "RunPart"
	Decide       = "decide" // the signal a lawyer's choice arrives on
	Go, Stop     = "go", "stop"

	noAccess = "NoAccess" // the person can no longer edit the project
	refused  = "Refused"  // trying again cannot help

	waitForLawyer = 7 * 24 * time.Hour
)

// Plan is what the planning step decided.
type Plan struct {
	Parts    []string
	Ask      bool
	Parallel int
}

// steps sets the limits of one step. A worker can die in the middle of any step,
// even a quick one, and Temporal notices only when a limit passes. So a step
// either ends within DeadAfter or reports with KeepAlive.
func steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{noAccess, refused}}})
}

func is(err error, kind string) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.Type() == kind
}

// RunRecipe plans, asks when the job is large, then reads each document in its
// own part. Stopping keeps what was already found.
func RunRecipe(ctx workflow.Context, run string) error {
	var a *Activities
	end := func(status string, cause error) error {
		// The run may be cancelled already. Its ending is recorded all the same.
		clean, _ := workflow.NewDisconnectedContext(ctx)
		if is(cause, noAccess) {
			return workflow.ExecuteActivity(steps(clean, temporalx.DeadAfter, 0, 20), a.Abandon, run).Get(clean, nil)
		}
		err := workflow.ExecuteActivity(steps(clean, 5*time.Minute, temporalx.DeadAfter, 20), a.Finish, run, status).Get(clean, nil)
		if is(err, noAccess) {
			return workflow.ExecuteActivity(steps(clean, temporalx.DeadAfter, 0, 20), a.Abandon, run).Get(clean, nil)
		}
		return err
	}
	var plan Plan
	if err := workflow.ExecuteActivity(steps(ctx, 5*time.Minute, temporalx.DeadAfter, 8), a.Plan, run).Get(ctx, &plan); err != nil {
		if is(err, refused) {
			return nil // the reason is already saved for the lawyer
		}
		return end("failed", err)
	}
	decisions := workflow.GetSignalChannel(ctx, Decide)
	if plan.Ask {
		choice := Stop
		for {
			if ok, _ := decisions.ReceiveWithTimeout(ctx, waitForLawyer, &choice); !ok {
				choice = Stop
			}
			if choice == Go || choice == Stop {
				break
			}
		}
		if choice == Stop {
			return end("stopped", nil)
		}
		if err := workflow.ExecuteActivity(steps(ctx, temporalx.DeadAfter, 0, 8), a.Working, run).Get(ctx, nil); err != nil {
			return end("failed", err)
		}
	}
	work, cancel := workflow.WithCancel(ctx)
	stopped := false
	workflow.Go(work, func(c workflow.Context) {
		for !stopped {
			var choice string
			s := workflow.NewSelector(c)
			s.AddReceive(decisions, func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(c, &choice) })
			s.AddReceive(c.Done(), func(workflow.ReceiveChannel, bool) { choice = "done" })
			s.Select(c)
			if choice == "done" {
				return
			}
			if choice == Stop {
				stopped = true
				cancel()
			}
		}
	})
	slots := workflow.NewSemaphore(work, int64(max(plan.Parallel, 1)))
	all := workflow.NewWaitGroup(ctx)
	var lost error
	for _, part := range plan.Parts {
		if slots.Acquire(work, 1) != nil || lost != nil {
			break
		}
		all.Add(1)
		workflow.Go(work, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			child := workflow.WithChildOptions(c, workflow.ChildWorkflowOptions{WorkflowID: "part-" + part, ParentClosePolicy: enums.PARENT_CLOSE_POLICY_REQUEST_CANCEL, WaitForCancellation: true})
			if err := workflow.ExecuteChildWorkflow(child, PartName, run, part).Get(c, nil); is(err, noAccess) {
				lost = err
				cancel()
			}
		})
	}
	all.Wait(ctx)
	if !stopped {
		cancel() // ends the listener above
	}
	if stopped {
		return end("stopped", nil)
	}
	return end("finished", lost)
}

// RunPart reads one document. Dates are found first by plain code and kept even
// when sorting them fails.
func RunPart(ctx workflow.Context, run, part string) error {
	var a *Activities
	note := ""
	err := workflow.ExecuteActivity(steps(ctx, 30*time.Minute, temporalx.DeadAfter, 8), a.FindDates, run, part).Get(ctx, nil)
	status := "failed"
	if err == nil {
		status = "done"
		err = workflow.ExecuteActivity(steps(ctx, 6*time.Hour, temporalx.DeadAfter, 5), a.SortDates, run, part).Get(ctx, &note)
		if err != nil || note != "" {
			status = "partial"
		}
		if err != nil && note == "" {
			note = "not_sorted"
		}
	}
	if is(err, noAccess) || temporal.IsCanceledError(err) {
		return err
	}
	return workflow.ExecuteActivity(steps(ctx, temporalx.DeadAfter, 0, 20), a.ClosePart, run, part, status, note).Get(ctx, nil)
}
