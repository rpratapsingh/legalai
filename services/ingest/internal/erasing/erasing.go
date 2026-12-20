// Package erasing carries out deletions that were approved and whose time in the
// trash is over. It names a deletion and nothing else; core and the other
// services' databases decide what that allows. Temporal sees IDs and counts.
package erasing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/files"
	"legalai.local/legalai/libs/go/temporalx"
)

const (
	Queue        = "ingest"
	AgentsQueue  = "agents"
	DueName      = "EraseDue"
	WorkflowName = "Erase"
	Prefix       = "erasing-"
	EraseWork    = "EraseWork" // in the agents service

	rounds = 5
)

// EveryHour sets the hourly look. Every copy of the service asks; one is kept.
func EveryHour(ctx context.Context, t client.Client) error {
	_, err := t.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "erase-due", TaskQueue: Queue, CronSchedule: "7 * * * *",
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING}, DueName)
	return err
}

// Now looks once, and waits until that look is over.
func Now(ctx context.Context, t client.Client) error {
	run, err := t.ExecuteWorkflow(ctx, client.StartWorkflowOptions{ID: "erase-due-now", TaskQueue: Queue,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING}, DueName)
	if err != nil {
		return errors.New("the job service did not answer")
	}
	return run.Get(ctx, nil)
}

func step(ctx workflow.Context, queue string, longest time.Duration) workflow.Context {
	return workflow.WithActivityOptions(ctx, workflow.ActivityOptions{TaskQueue: queue, StartToCloseTimeout: longest, HeartbeatTimeout: temporalx.DeadAfter,
		RetryPolicy: &temporal.RetryPolicy{InitialInterval: time.Second, MaximumInterval: 5 * time.Minute}}) // for as long as it takes
}

// EraseDue starts one run for each deletion that is due.
func EraseDue(ctx workflow.Context) error {
	var due []string
	if err := workflow.ExecuteActivity(step(ctx, Queue, time.Minute), Prefix+"Due").Get(ctx, &due); err != nil {
		return err
	}
	for _, id := range due {
		child := workflow.WithChildOptions(ctx, workflow.ChildWorkflowOptions{WorkflowID: "erase-" + id, TaskQueue: Queue,
			ParentClosePolicy: enums.PARENT_CLOSE_POLICY_ABANDON, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE})
		err := workflow.ExecuteChildWorkflow(child, WorkflowName, id).GetChildWorkflowExecution().Get(ctx, nil)
		if err != nil && !temporal.IsWorkflowExecutionAlreadyStartedError(err) {
			workflow.GetLogger(ctx).Error("an approved deletion could not be started", "deletion", id)
		}
	}
	return nil
}

type Found struct{ Passages, Stored int64 }

// Erase counts, erases and counts again. The record is written only when nothing
// is left. What others took from a file goes first, because finding it needs the
// file's passages.
func Erase(ctx workflow.Context, id string) error {
	var started bool
	if err := workflow.ExecuteActivity(step(ctx, Queue, time.Minute), Prefix+"Start", id).Get(ctx, &started); err != nil || !started {
		return err
	}
	work := func(countOnly bool) (n int64, err error) {
		return n, workflow.ExecuteActivity(step(ctx, AgentsQueue, time.Hour), EraseWork, id, countOnly).Get(ctx, &n)
	}
	stored := func(countOnly bool) (f Found, err error) {
		return f, workflow.ExecuteActivity(step(ctx, Queue, 6*time.Hour), Prefix+"EraseStored", id, countOnly).Get(ctx, &f)
	}
	w, e1 := work(true)
	f, e2 := stored(true)
	if err := errors.Join(e1, e2); err != nil {
		return err
	}
	if err := workflow.ExecuteActivity(step(ctx, Queue, time.Minute), Prefix+"Count", id, w, f).Get(ctx, nil); err != nil {
		return err
	}
	for round := range rounds {
		if round > 0 {
			if err := workflow.Sleep(ctx, time.Minute); err != nil {
				return err
			}
		}
		if _, err := work(false); err != nil {
			return err
		}
		if left, err := work(true); err != nil {
			return err
		} else if left > 0 {
			continue
		}
		if _, err := stored(false); err != nil {
			return err
		}
		left, e1 := stored(true)
		again, e2 := work(true)
		if err := errors.Join(e1, e2); err != nil {
			return err
		}
		if left == (Found{}) && again == 0 {
			return workflow.ExecuteActivity(step(ctx, Queue, time.Minute), Prefix+"Finish", id).Get(ctx, nil)
		}
	}
	// The hourly look tries again. The state stays "erasing", which admins see.
	return temporal.NewApplicationError("something is left after erasing", "Left")
}

type Activities struct {
	Core   corepb.DeletionServiceClient
	Search spb.SearchEraseServiceClient
	Files  *files.Store
}

func plain(what string, err error) error {
	if err == nil {
		return nil
	}
	if c := status.Code(err); c == codes.NotFound || c == codes.InvalidArgument {
		return temporal.NewNonRetryableApplicationError(what+": no such deletion", "Gone", nil)
	}
	return errors.New(what + " failed")
}

func (a *Activities) Due(ctx context.Context) ([]string, error) {
	r, err := a.Core.ListDue(ctx, &corepb.ListDueRequest{})
	if err != nil {
		return nil, plain("looking for what is due", err)
	}
	return r.DeletionIds, nil
}

func (a *Activities) Start(ctx context.Context, id string) (bool, error) {
	r, err := a.Core.StartErasing(ctx, &corepb.StartErasingRequest{DeletionId: id})
	return err == nil && r.Started, plain("starting", err)
}

func (a *Activities) Count(ctx context.Context, id string, work int64, f Found) error {
	_, err := a.Core.SaveCounts(ctx, &corepb.SaveCountsRequest{DeletionId: id, Work: work, Passages: f.Passages, Stored: f.Stored})
	return plain("saving the counts", err)
}

func (a *Activities) Finish(ctx context.Context, id string) error {
	_, err := a.Core.FinishErasing(ctx, &corepb.FinishErasingRequest{DeletionId: id})
	return plain("finishing", err)
}

// EraseStored asks core once more where to look, so the place is never taken from
// the job itself.
func (a *Activities) EraseStored(ctx context.Context, id string, countOnly bool) (out Found, err error) {
	defer temporalx.KeepAlive(ctx)()
	at, err := a.Core.StartErasing(ctx, &corepb.StartErasingRequest{DeletionId: id})
	if err != nil {
		return out, plain("looking up the deletion", err)
	}
	if !at.Started {
		return out, temporal.NewNonRetryableApplicationError("no longer allowed", "Gone", nil)
	}
	firm, e1 := uuid.Parse(at.FirmId)
	project, e2 := uuid.Parse(at.ProjectId)
	if errors.Join(e1, e2) != nil {
		return out, errors.New("core gave no place")
	}
	var document *uuid.UUID
	if at.DocumentId != "" {
		d, err := uuid.Parse(at.DocumentId)
		if err != nil {
			return out, errors.New("core gave no place")
		}
		document = &d
	}
	r, err := a.Search.ErasePassages(ctx, &spb.ErasePassagesRequest{DeletionId: id, CountOnly: countOnly})
	if err != nil {
		return out, plain("erasing passages", err)
	}
	out.Passages = r.Found
	if out.Stored, err = a.Files.Erase(ctx, firm, project, document, countOnly); err != nil {
		return out, errors.New("erasing stored files failed")
	}
	return out, nil
}
