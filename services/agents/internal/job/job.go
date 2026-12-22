// Package job holds what every long task needs: the person's identity at each
// step, short transactions, and errors that say nothing about a document.
package job

import (
	"context"
	"crypto/ed25519"
	"errors"
	"legalai.local/legalai/libs/go/rpcerr"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/temporal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/firmdb"
	"legalai.local/legalai/libs/go/usage"
)

// NoAccess is the error type that means the person can no longer edit the matter.
const NoAccess = "NoAccess"

type Base struct {
	DB     *firmdb.DB
	Work   corepb.WorkServiceClient
	Public ed25519.PublicKey
}

// Plain hides the details of an error from Temporal, which must not hold text
// from a document.
func Plain(what string, err error) error {
	if err == nil {
		return nil
	}
	var app *temporal.ApplicationError
	if errors.As(err, &app) {
		return err
	}
	switch rpcerr.Of(err) {
	case rpcerr.NotFound: // gone, or the person may no longer see it
		return temporal.NewNonRetryableApplicationError("stopped", NoAccess, nil)
	case rpcerr.Stopped:
		if errors.Is(err, context.DeadlineExceeded) || status.Code(err) == codes.DeadlineExceeded {
			break // out of time is a fault: try again
		}
		return context.Canceled
	}
	return errors.New(what + " failed")
}

// Is says whether an error, however wrapped, is of this type.
func Is(err error, kind string) bool {
	var app *temporal.ApplicationError
	return errors.As(err, &app) && app.Type() == kind
}

// Open asks core again at every step, so losing access stops the work.
func (b Base) Open(ctx context.Context, work string) (who authz.AccessScope, matter uuid.UUID, err error) {
	job, err := b.Work.OpenWork(ctx, &corepb.OpenWorkRequest{WorkId: work})
	if err != nil {
		return who, matter, Plain("opening the task", err)
	}
	if who, err = authz.Verify(b.Public, job.Scope); err != nil {
		return who, matter, errors.New("the identity was not accepted")
	}
	if matter, err = uuid.Parse(job.MatterId); err == nil {
		usage.Set(ctx, who, matter) // model calls of this step are counted for them
	}
	return who, matter, err
}

// Save runs one short transaction. No model is ever called inside it.
func (b Base) Save(ctx context.Context, who authz.AccessScope, what string, do func(pgx.Tx) error) error {
	return Plain(what, b.DB.Write(ctx, who, do))
}
