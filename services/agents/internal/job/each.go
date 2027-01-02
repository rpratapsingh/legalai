package job

import (
	"cmp"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"legalai.local/legalai/libs/go/temporalx"
)

// Steps sets how long a step may take and how often it is tried.
func Steps(ctx workflow.Context, limit, beat time.Duration, tries int32) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: limit, HeartbeatTimeout: beat, WaitForCancellation: true,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: time.Minute, MaximumAttempts: tries, NonRetryableErrorTypes: []string{NoAccess}}})
}

// Each does one step for every item of a run, some at the same time. An item that
// fails does not stop the others. It stops on the signal, and when the person who
// started it loses access. The steps are named prefix + Next (gives the items),
// Do, Failed, Finish and Abandon, and get only IDs. Steps named in then run once,
// after every item and before Finish.
func Each(ctx workflow.Context, prefix, signal, run string, parallel int, longest time.Duration, then ...string) error {
	clean, _ := workflow.NewDisconnectedContext(ctx)
	end := func(status string, cause error) error {
		var err error
		if !Is(cause, NoAccess) {
			err = workflow.ExecuteActivity(Steps(clean, time.Minute, 0, 20), prefix+"Finish", run, status).Get(clean, nil)
		}
		if Is(cause, NoAccess) || Is(err, NoAccess) {
			return workflow.ExecuteActivity(Steps(clean, time.Minute, 0, 20), prefix+"Abandon", run).Get(clean, nil)
		}
		return err
	}
	work, cancel := workflow.WithCancel(ctx)
	defer cancel()
	stopped := false
	workflow.Go(work, func(c workflow.Context) {
		s := workflow.NewSelector(c)
		s.AddReceive(workflow.GetSignalChannel(ctx, signal), func(ch workflow.ReceiveChannel, _ bool) { ch.Receive(c, nil); stopped = true; cancel() })
		s.AddReceive(c.Done(), func(workflow.ReceiveChannel, bool) {})
		s.Select(c)
	})
	over := func(err error) error {
		if stopped {
			return end("stopped", nil)
		}
		return end("failed", err)
	}
	var items []string
	if err := workflow.ExecuteActivity(Steps(work, time.Minute, 0, 10), prefix+"Next", run).Get(work, &items); err != nil {
		return over(err)
	}
	slots, all := workflow.NewSemaphore(work, int64(max(parallel, 1))), workflow.NewWaitGroup(work)
	var lost error
	for _, id := range items {
		if err := slots.Acquire(work, 1); err != nil || lost != nil {
			break
		}
		all.Add(1)
		workflow.Go(work, func(c workflow.Context) {
			defer all.Done()
			defer slots.Release(1)
			err := workflow.ExecuteActivity(Steps(c, longest, temporalx.DeadAfter, 4), prefix+"Do", run, id).Get(c, nil)
			if err != nil && !Is(err, NoAccess) && !temporal.IsCanceledError(err) {
				err = workflow.ExecuteActivity(Steps(c, time.Minute, 0, 8), prefix+"Failed", run, id).Get(c, nil)
			}
			if err != nil {
				lost = cmp.Or(lost, err)
			}
		})
	}
	all.Wait(clean) // a stop waits for what is being saved
	if err := cmp.Or(lost, work.Err()); err != nil {
		return over(err)
	}
	for _, step := range then {
		if err := workflow.ExecuteActivity(Steps(work, longest, temporalx.DeadAfter, 4), prefix+step, run).Get(work, nil); err != nil {
			return over(err)
		}
	}
	return end("done", nil)
}
