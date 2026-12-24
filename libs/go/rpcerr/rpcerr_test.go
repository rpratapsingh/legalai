package rpcerr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func pg(code string) error {
	// The message quotes a stored value, as a real one can.
	return &pgconn.PgError{Code: code, Message: "Asha v. Ravi, the secret name"}
}

func TestEachErrorHasItsKind(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want Kind
	}{
		{"no rows", pgx.ErrNoRows, NotFound},
		{"our functions: not found", pg("P0002"), NotFound},
		{"the row rules refused it", pg("42501"), NotFound},
		{"another service: not found", status.Error(codes.NotFound, "x"), NotFound},
		{"another service: not allowed", status.Error(codes.PermissionDenied, "x"), NotFound},
		{"a rule of the data", pg("23514"), Invalid},
		{"a missing reference", pg("23503"), Invalid},
		{"another service: not valid", status.Error(codes.InvalidArgument, "x"), Invalid},
		{"a duplicate", pg("23505"), Taken},
		{"another service: taken", status.Error(codes.AlreadyExists, "x"), Taken},
		{"a hold or a wall", pg("55006"), InUse},
		{"another service: in use", status.Error(codes.FailedPrecondition, "x"), InUse},
		{"the monthly limit", pg("53400"), OverLimit},
		{"another service: the limit", status.Error(codes.ResourceExhausted, "x"), OverLimit},
		{"a bad key", pg("28000"), BadKey},
		{"the caller left", context.Canceled, Stopped},
		{"out of time", context.DeadlineExceeded, Stopped},
		{"another service: stopped", status.Error(codes.Canceled, "x"), Stopped},
		{"another database code", pg("40001"), Failed},
		{"another service is down", status.Error(codes.Unavailable, "x"), Failed},
		{"anything else", errors.New("boom"), Failed},
		{"no error", nil, Failed},
		{"wrapped no rows", fmt.Errorf("open: %w", pgx.ErrNoRows), NotFound},
		{"wrapped database error", fmt.Errorf("save: %w", pg("42501")), NotFound},
		{"wrapped context", fmt.Errorf("wait: %w", context.Canceled), Stopped},
	}
	for _, c := range cases {
		if got := Of(c.err); got != c.want {
			t.Errorf("%s: got %d, want %d", c.name, got, c.want)
		}
	}
}

// The rule the whole product depends on: missing and hidden look the same.
func TestMissingAndHiddenGetTheSameAnswer(t *testing.T) {
	ctx := context.Background()
	for _, err := range []error{pgx.ErrNoRows, pg("P0002"), pg("42501")} {
		got := Status(ctx, "test", err)
		if status.Code(got) != codes.NotFound || status.Convert(got).Message() != "not found" {
			t.Errorf("%v: got %v", err, got)
		}
		if code, words := HTTP(Of(err)); code != http.StatusNotFound || words != "not found" {
			t.Errorf("%v: got %d %q", err, code, words)
		}
	}
}

func TestStatusForEachKind(t *testing.T) {
	ctx := context.Background()
	want := map[error]codes.Code{
		pg("23514"):              codes.InvalidArgument,
		pg("23505"):              codes.AlreadyExists,
		pg("55006"):              codes.FailedPrecondition,
		pg("53400"):              codes.ResourceExhausted,
		pg("28000"):              codes.Unauthenticated,
		pg("40001"):              codes.Unavailable,
		errors.New("boom"):       codes.Unavailable,
		context.DeadlineExceeded: codes.DeadlineExceeded,
	}
	for err, code := range want {
		if got := status.Code(Status(ctx, "test", err)); got != code {
			t.Errorf("%v: got %v, want %v", err, got, code)
		}
	}
	if Status(ctx, "test", nil) != nil {
		t.Error("no error must stay no error")
	}
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if got := status.Code(Status(gone, "test", errors.New("read: closed"))); got != codes.Canceled {
		t.Errorf("a caller that left: got %v", got)
	}
}

func TestHTTPForEachKind(t *testing.T) {
	want := map[Kind]int{
		NotFound: 404, Invalid: 400, Taken: 409, InUse: 409, OverLimit: 402, BadKey: 401, Stopped: 503, Failed: 500,
	}
	for k, code := range want {
		if got, words := HTTP(k); got != code || words == "" {
			t.Errorf("kind %d: got %d %q, want %d", k, got, words, code)
		}
	}
}

// Database messages can quote what a lawyer stored, so neither the answer nor
// the log may carry them.
func TestNothingStoredIsRepeated(t *testing.T) {
	var log bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&log, nil)))
	defer slog.SetDefault(old)

	for _, code := range []string{"P0002", "42501", "23514", "23505", "55006", "53400", "28000", "40001"} {
		err := pg(code)
		answer := status.Convert(Status(context.Background(), "test", err)).Message()
		_, words := HTTP(Of(err))
		for _, said := range []string{answer, words, log.String()} {
			if strings.Contains(said, "secret") {
				t.Fatalf("%s: the stored value got out: %q", code, said)
			}
		}
	}
	if !strings.Contains(log.String(), `"pg_code":"40001"`) {
		t.Errorf("the unknown failure must be logged with its code: %s", log.String())
	}
}

func TestGoRulesGetTheirKind(t *testing.T) {
	for err, want := range map[error]Kind{ErrNotFound: NotFound, ErrInvalid: Invalid, ErrTaken: Taken, ErrInUse: InUse, ErrOverLimit: OverLimit,
		fmt.Errorf("usage: %w", ErrNotFound): NotFound} {
		if got := Of(err); got != want {
			t.Errorf("%v is %v, not %v", err, got, want)
		}
	}
	if !Hidden(ErrNotFound) {
		t.Error("ErrNotFound is not hidden")
	}
}
