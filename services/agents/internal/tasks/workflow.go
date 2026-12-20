// Package tasks runs a request in which the model chooses the steps. Temporal
// holds the order and only IDs. What was asked, read and shown is in our own
// database, behind the matter's access rules.
package tasks

import (
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"legalai.local/legalai/libs/go/temporalx"
	"legalai.local/legalai/services/agents/internal/job"
)

const (
	WorkflowName  = "RunTask"
	Prefix        = "Task" // goes before each step's name, since recipes have a Finish too
	Signal        = "task"
	Stop, Replied = "stop", "replied"

	waitForLawyer = 7 * 24 * time.Hour
	// Longest is the most a task can take: a wait for each question, and the work.
	Longest = 30 * 24 * time.Hour
)

// Turn is what one model turn led to.
type Turn struct {
	Steps []string // tools it asked for
	Done  bool     // it has gathered enough, or a limit was reached
}

func steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat, WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{job.NoAccess}}})
}

// RunTask thinks, uses tools and thinks again, until the model has enough or a
// limit is reached. Then the answer is written from what was found.
func RunTask(ctx workflow.Context, task string, parallel int) error {
	clean, _ := workflow.NewDisconnectedContext(ctx)
	end := func(status string, cause error) error {
		var err error
		if !job.Is(cause, job.NoAccess) {
			err = workflow.ExecuteActivity(steps(clean, temporalx.DeadAfter, 0, 20), Prefix+"Finish", task, status).Get(clean, nil)
		}
		if job.Is(cause, job.NoAccess) || job.Is(err, job.NoAccess) {
			return workflow.ExecuteActivity(steps(clean, temporalx.DeadAfter, 0, 20), Prefix+"Abandon", task).Get(clean, nil)
		}
		return err
	}

	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	stopped, replies := false, 0
	signals := workflow.GetSignalChannel(ctx, Signal)
	workflow.Go(work, func(c workflow.Context) {
		for {
			var said string
			s := workflow.NewSelector(c)
			s.AddReceive(signals, func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(c, &said) })
			s.AddReceive(c.Done(), func(workflow.ReceiveChannel, bool) { said = "over" })
			s.Select(c)
			switch said {
			case "over":
				return
			case Stop:
				stopped = true
				cancel()
				return
			case Replied:
				replies++
			}
		}
	})

	var verdict string
	if err := workflow.ExecuteActivity(steps(work, 3*time.Minute, temporalx.DeadAfter, 5), Prefix+"Admit", task).Get(work, &verdict); err != nil {
		return end(failed(stopped), err)
	}
	if verdict != "" {
		return end(verdict, nil)
	}
	answered := 0
	for n := 0; ; n++ {
		var t Turn
		if err := workflow.ExecuteActivity(steps(work, 10*time.Minute, temporalx.DeadAfter, 5), Prefix+"Think", task, n).Get(work, &t); err != nil {
			return end(failed(stopped), err)
		}
		if t.Done {
			break
		}
		asks, err := useTools(work, task, t.Steps, parallel)
		if err != nil {
			return end(failed(stopped), err)
		}
		if asks {
			answered++
			want := answered
			if ok, err := workflow.AwaitWithTimeout(work, waitForLawyer, func() bool { return replies >= want }); err != nil || !ok {
				return end("stopped", err)
			}
		}
	}
	var status string
	if err := workflow.ExecuteActivity(steps(work, 15*time.Minute, temporalx.DeadAfter, 4), Prefix+"Write", task).Get(work, &status); err != nil {
		return end(failed(stopped), err)
	}
	return end(status, nil)
}

// useTools runs them side by side and says whether one asked the lawyer something.
func useTools(ctx workflow.Context, task string, ids []string, parallel int) (asks bool, err error) {
	slots, all := workflow.NewSemaphore(ctx, int64(max(parallel, 1))), workflow.NewWaitGroup(ctx)
	for _, id := range ids {
		if e := slots.Acquire(ctx, 1); e != nil {
			err = e
			break
		}
		all.Add(1)
		workflow.Go(ctx, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			waits := false
			if e := workflow.ExecuteActivity(steps(c, 5*time.Minute, temporalx.DeadAfter, 5), Prefix+"UseTool", task, id).Get(c, &waits); e != nil {
				err = e
			}
			asks = asks || waits
		})
	}
	all.Wait(ctx)
	return asks, err
}

func failed(stopped bool) string {
	if stopped {
		return "stopped"
	}
	return "failed"
}
