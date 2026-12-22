package temporalx

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/interceptor"
	"go.temporal.io/sdk/temporal"

	"legalai.local/legalai/libs/go/telemetry"
)

// Measured times every step of a long job by its name.
type Measured struct {
	interceptor.WorkerInterceptorBase
}

func (*Measured) InterceptActivity(_ context.Context, next interceptor.ActivityInboundInterceptor) interceptor.ActivityInboundInterceptor {
	return &measured{interceptor.ActivityInboundInterceptorBase{Next: next}}
}

type measured struct {
	interceptor.ActivityInboundInterceptorBase
}

func (m *measured) ExecuteActivity(ctx context.Context, in *interceptor.ExecuteActivityInput) (any, error) {
	began := time.Now()
	out, err := m.Next.ExecuteActivity(ctx, in)
	info, how := activity.GetInfo(ctx), outcome(err)
	telemetry.Step(info.ActivityType.Name, how, time.Since(began))
	// The task's ID is ours, such as task-<uuid>. An error's text is left out: it can quote a file.
	level := slog.LevelInfo
	if how != "ok" {
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, "step", "step", info.ActivityType.Name, "task", info.WorkflowExecution.ID, "attempt", info.Attempt, "outcome", how, "ms", time.Since(began).Milliseconds())
	return out, err
}

// outcome keeps apart what will be tried again and what is over.
func outcome(err error) string {
	var app *temporal.ApplicationError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &app) && app.NonRetryable(), errors.Is(err, context.Canceled):
		return "ended"
	}
	return "again"
}
