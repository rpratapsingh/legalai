// Package job holds what every long task needs: the person's identity at each
// step, short transactions, and errors that say nothing about a document.
package job

import (
	"context"
	"crypto/ed25519"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"go.temporal.io/sdk/temporal"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/authz"
	"legalai.local/legalai/libs/go/tenantdb"
	"legalai.local/legalai/libs/go/usage"
)

// NoAccess is the error type that means the person can no longer edit the project.
const NoAccess = "NoAccess"

type Base struct {
	DB     *tenantdb.DB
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
	var pg *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || status.Code(err) == codes.NotFound || errors.As(err, &pg) && pg.Code == "42501" {
		return temporal.NewNonRetryableApplicationError("stopped", NoAccess, nil)
	}
	if errors.Is(err, context.Canceled) || status.Code(err) == codes.Canceled {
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
func (b Base) Open(ctx context.Context, work string) (who authz.AccessScope, project uuid.UUID, err error) {
	job, err := b.Work.OpenWork(ctx, &corepb.OpenWorkRequest{WorkId: work})
	if err != nil {
		return who, project, Plain("opening the task", err)
	}
	if who, err = authz.Verify(b.Public, job.Scope); err != nil {
		return who, project, errors.New("the identity was not accepted")
	}
	if project, err = uuid.Parse(job.ProjectId); err == nil {
		usage.Set(ctx, who, project) // model calls of this step are counted for them
	}
	return who, project, err
}

// Save runs one short transaction. No model is ever called inside it.
func (b Base) Save(ctx context.Context, who authz.AccessScope, what string, do func(pgx.Tx) error) error {
	return Plain(what, b.DB.Write(ctx, who, do))
}
