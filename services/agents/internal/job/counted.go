package job

import (
	"context"

	"go.temporal.io/sdk/interceptor"

	"legalai.local/legalai/libs/go/usage"
)

// Counted lets every step say whom its model calls are for, once Open has found
// out. Without it they would be counted for nobody.
type Counted struct {
	interceptor.WorkerInterceptorBase
}

func (*Counted) InterceptActivity(_ context.Context, next interceptor.ActivityInboundInterceptor) interceptor.ActivityInboundInterceptor {
	return &counted{interceptor.ActivityInboundInterceptorBase{Next: next}}
}

type counted struct {
	interceptor.ActivityInboundInterceptorBase
}

func (c *counted) ExecuteActivity(ctx context.Context, in *interceptor.ExecuteActivityInput) (any, error) {
	return c.Next.ExecuteActivity(usage.Track(ctx), in)
}
