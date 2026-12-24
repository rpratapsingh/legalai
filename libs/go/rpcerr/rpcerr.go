// Package rpcerr decides what a caller is told when something fails: in a gRPC
// answer between services, or in an HTTP answer to the browser. Every service
// uses it, so the same failure gets the same answer everywhere.
//
// The one rule that matters most: something missing and something the row
// rules hide get the same answer, "not found", so nobody can learn that a
// matter they may not see exists.
//
// Errors from the database can quote stored values, so only their code is ever
// logged, never their message.
package rpcerr

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Kind is what went wrong, as far as a caller may know.
type Kind int

const (
	// Failed is anything else: a fault of ours or of a service we called. It is
	// logged, and the caller is only told to try again.
	Failed Kind = iota
	// NotFound is missing, or hidden by the row rules.
	NotFound
	// Invalid is a value a rule of the data refuses.
	Invalid
	// Taken is a name or address that is already in use.
	Taken
	// InUse is something a legal hold, an ethical wall or a newer approved
	// version keeps as it is.
	InUse
	// OverLimit is a firm that has used its monthly limit.
	OverLimit
	// BadKey is a key that is not valid, such as a user sync key.
	BadKey
	// Stopped is a caller that gave up or ran out of time.
	Stopped
)

// Codes the database raises. Our own functions raise these on purpose; the row
// rules raise 42501 themselves when they refuse a write.
const (
	noData       = "P0002" // our functions: not found
	notAllowed   = "42501" // the row rules, or our functions: not allowed, said as not found
	checkFailed  = "23514"
	noReference  = "23503"
	duplicate    = "23505"
	inUse        = "55006"
	limitReached = "53400"
	badKey       = "28000"
)

// Errors that Go code returns for a rule it decided itself, now that business
// steps run in Go rather than in database functions. Wrap them freely:
// Of finds them through any wrapping.
var (
	ErrNotFound  = &kindError{NotFound, "not found"}
	ErrInvalid   = &kindError{Invalid, "not valid"}
	ErrTaken     = &kindError{Taken, "already taken"}
	ErrInUse     = &kindError{InUse, "kept as it is"}
	ErrOverLimit = &kindError{OverLimit, "the monthly limit is used up"}
)

type kindError struct {
	kind Kind
	text string
}

func (e *kindError) Error() string { return e.text }

// Of says which kind of failure err is. It reads database errors, gRPC answers
// from other services and the context, through any wrapping.
func Of(err error) Kind {
	if err == nil {
		return Failed
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return Stopped
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return NotFound
	}
	var mine *kindError
	if errors.As(err, &mine) {
		return mine.kind
	}
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		switch pg.Code {
		case noData, notAllowed:
			return NotFound
		case checkFailed, noReference:
			return Invalid
		case duplicate:
			return Taken
		case inUse:
			return InUse
		case limitReached:
			return OverLimit
		case badKey:
			return BadKey
		}
		return Failed
	}
	if s, ok := status.FromError(err); ok {
		switch s.Code() {
		case codes.NotFound, codes.PermissionDenied:
			return NotFound
		case codes.InvalidArgument:
			return Invalid
		case codes.AlreadyExists:
			return Taken
		case codes.FailedPrecondition:
			return InUse
		case codes.ResourceExhausted:
			return OverLimit
		case codes.Canceled, codes.DeadlineExceeded:
			return Stopped
		}
	}
	return Failed
}

// Hidden says whether err means missing or hidden: the answer is "not found".
func Hidden(err error) bool { return Of(err) == NotFound }

// Code is the database's code for err, or "" when it is not a database error.
// It is safe to log, unlike the error's message.
func Code(err error) string {
	var pg *pgconn.PgError
	if errors.As(err, &pg) {
		return pg.Code
	}
	return ""
}

// Status turns err into the gRPC answer for another service. what names the
// call in the log, such as "search" or "open work".
func Status(ctx context.Context, what string, err error) error {
	if err == nil {
		return nil
	}
	k := Of(err)
	if k == Failed && ctx.Err() != nil {
		k = Stopped // the caller left, which is why the call broke
	}
	switch k {
	case NotFound:
		return status.Error(codes.NotFound, "not found")
	case Invalid:
		return status.Error(codes.InvalidArgument, "the request is not valid")
	case Taken:
		return status.Error(codes.AlreadyExists, "that is already taken")
	case InUse:
		return status.Error(codes.FailedPrecondition, "a legal hold, an ethical wall or a newer version keeps it as it is")
	case OverLimit:
		return status.Error(codes.ResourceExhausted, "the monthly limit is used up")
	case BadKey:
		return status.Error(codes.Unauthenticated, "the key is not valid")
	case Stopped:
		if ctx.Err() != nil {
			return status.FromContextError(ctx.Err()).Err()
		}
		if s, ok := status.FromError(err); ok {
			return s.Err() // another service's own answer
		}
		return status.FromContextError(err).Err()
	}
	slog.ErrorContext(ctx, "call failed", "call", what, "pg_code", Code(err), "grpc_code", status.Code(err).String())
	return status.Error(codes.Unavailable, "try again")
}

// HTTP is the status and the words for the browser for a kind of failure.
func HTTP(k Kind) (int, string) {
	switch k {
	case NotFound:
		return http.StatusNotFound, "not found"
	case Invalid:
		return http.StatusBadRequest, "the request is not valid"
	case Taken:
		return http.StatusConflict, "that is already taken"
	case InUse:
		return http.StatusConflict, "a legal hold, an ethical wall or a newer version keeps it as it is"
	case OverLimit:
		return http.StatusPaymentRequired, "your firm has used its limit for this month"
	case BadKey:
		return http.StatusUnauthorized, "the key is not valid"
	case Stopped:
		return http.StatusServiceUnavailable, "try again"
	}
	return http.StatusInternalServerError, "something went wrong"
}
