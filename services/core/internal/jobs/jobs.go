// Package jobs starts long work in Temporal. Only IDs are ever sent.
package jobs

import (
	"context"

	"github.com/google/uuid"
	enums "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
)

// Names shared with the ingest service; they are part of the contract.
const (
	IngestQueue  = "ingest"
	ReadDocument = "ReadDocument"
)

type Starter struct{ Temporal client.Client }

// ReadDocument starts reading an upload. Starting it twice runs it once.
func (s Starter) ReadDocument(ctx context.Context, document uuid.UUID) error {
	_, err := s.Temporal.ExecuteWorkflow(ctx, client.StartWorkflowOptions{
		ID: "document-" + document.String(), TaskQueue: IngestQueue,
		WorkflowIDReusePolicy:    enums.WORKFLOW_ID_REUSE_POLICY_REJECT_DUPLICATE,
		WorkflowIDConflictPolicy: enums.WORKFLOW_ID_CONFLICT_POLICY_USE_EXISTING,
	}, ReadDocument, document.String())
	return err
}
