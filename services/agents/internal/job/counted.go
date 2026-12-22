package job

import (
	"context"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"go.temporal.io/sdk/activity"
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
	ctx = usage.Track(ctx)
	if kind, id, ok := Work(activity.GetInfo(ctx).WorkflowExecution.ID); ok {
		ctx = usage.Work(ctx, kind, id) // so the record of each model call names its task, table or draft
	}
	return c.Next.ExecuteActivity(ctx, in)
}

var named = regexp.MustCompile(`^([a-z]+(?:-[a-z]+)*)-([0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})`)

// Work reads what a task is from its ID, such as "table-<id>" or "part-talk-<id>".
func Work(workflow string) (kind string, id uuid.UUID, ok bool) {
	m := named.FindStringSubmatch(workflow)
	if m == nil {
		return "", uuid.Nil, false
	}
	id, err := uuid.Parse(m[2])
	return strings.ReplaceAll(m[1], "-", "_"), id, err == nil
}
