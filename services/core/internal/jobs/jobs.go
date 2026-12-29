// Package jobs starts long work in Temporal. Only IDs are ever sent.
package jobs

import (
	"context"
	"time"

	"github.com/google/uuid"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

// Names shared with the ingest and agents services; they are part of the contract.
const (
	IngestQueue = "ingest"
	ReadFile    = "ReadFile"
	AgentsQueue = "agents"
	BriefMatter = "BriefMatter"
	BriefSignal = "files"
)

type Starter struct {
	Temporal client.Client
	// BriefAfter is how long a matter must have no newly read file before it is
	// gone over. Zero means three minutes.
	BriefAfter time.Duration
}

// Brief hands the agents' run that goes over a matter the work to do it with,
// starting the run if there is none. Each call starts its wait again.
func (s Starter) Brief(ctx context.Context, matter, work uuid.UUID) error {
	after := s.BriefAfter
	if after <= 0 {
		after = 3 * time.Minute
	}
	_, err := s.Temporal.SignalWithStartWorkflow(ctx, "brief-"+matter.String(), BriefSignal, work.String(), client.StartWorkflowOptions{
		TaskQueue: AgentsQueue, WorkflowIDReusePolicy: enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
	}, BriefMatter, matter.String(), int(after/time.Second))
	return err
}

// ReadFile starts reading an upload. Starting it twice runs it once.
func (s Starter) ReadFile(ctx context.Context, document uuid.UUID) error {
	_, err := s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "document-" + document.String(), TaskQueue: IngestQueue,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, ReadFile, document.String())
	return err
}

// ReadUnlocked reads a file again once its password has opened it. It is a run of
// its own, because the first one ended by asking for the password. It may be
// started again if the file turns out to be locked still.
func (s Starter) ReadUnlocked(ctx context.Context, document uuid.UUID) error {
	_, err := s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "document-" + document.String() + "-unlocked", TaskQueue: IngestQueue,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, ReadFile, document.String())
	return err
}

// ReadCopy reads a file that was first marked as a copy of another. It is a run of
// its own, because the first one ended there. It may be started again.
func (s Starter) ReadCopy(ctx context.Context, file uuid.UUID) error {
	_, err := s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "document-" + file.String() + "-copy", TaskQueue: IngestQueue,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_ALLOW_DUPLICATE,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, ReadFile, file.String())
	return err
}
