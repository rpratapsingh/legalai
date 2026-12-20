package temporalx

import (
	"context"
	"errors"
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
	telemetry.Step(activity.GetInfo(ctx).ActivityType.Name, outcome(err), time.Since(began))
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
