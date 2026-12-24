// Package erasing removes what the agents service and the threads keep of a
// deleted matter or file. The job that calls it runs in the ingest service.
package erasing

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"

	mpb "legalai.local/legalai/contracts/gen/go/modelgwv1"
	rpb "legalai.local/legalai/contracts/gen/go/researchv1"
	spb "legalai.local/legalai/contracts/gen/go/searchv1"
	"legalai.local/legalai/libs/go/erase"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/temporalx"
)

// Name is part of the contract with the ingest service.
const Name = "EraseWork"

type Eraser struct {
	DB      *firmdb.DB
	Files   spb.SearchEraseServiceClient
	Threads rpb.ThreadEraseServiceClient
	Records mpb.RecordEraseServiceClient // what was sent to the models and came back
}

// EraseWork is safe to repeat. It says how many rows it found. Errors name the
// step only, because Temporal keeps them.
func (e *Eraser) EraseWork(ctx context.Context, deletion string, countOnly bool) (found int64, err error) {
	defer temporalx.KeepAlive(ctx)()
	id, err := uuid.Parse(deletion)
	if err != nil {
		return 0, temporal.NewNonRetryableApplicationError("not a deletion", "BadID", nil)
	}
	passages, err := erase.Passages(ctx, e.Files, deletion)
	if err != nil {
		return 0, errors.New("listing the passages failed")
	}
	if _, err := e.DB.Erase(ctx, "agents_erase", id, func(tx pgx.Tx, what firmdb.Erased) error {
		found, err = eraseAgents(ctx, tx, what, passages, countOnly)
		return err
	}); err != nil {
		return 0, errors.New("erasing the agents' work failed")
	}
	threads, err := e.Threads.EraseThreads(ctx, &rpb.EraseThreadsRequest{DeletionId: deletion, CountOnly: countOnly})
	if err != nil {
		return 0, errors.New("erasing the threads failed")
	}
	records, err := e.Records.EraseRecords(ctx, &mpb.EraseRecordsRequest{DeletionId: deletion, CountOnly: countOnly, Passages: passages})
	if err != nil {
		return 0, errors.New("erasing the records of model calls failed")
	}
	return found + threads.Found + records.Found, nil
}
