package temporalx

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/trace"
	commonpb "go.temporal.io/api/common/v1"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"
)

var seen = make(chan string, 4)

func step(ctx context.Context) error {
	seen <- trace.SpanContextFromContext(ctx).TraceID().String()
	return nil
}

func child(ctx workflow.Context) error {
	seen <- Reference(ctx)
	ctx = workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	return workflow.ExecuteActivity(ctx, step).Get(ctx, nil)
}

func parent(ctx workflow.Context) error {
	seen <- Reference(ctx)
	a := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{StartToCloseTimeout: time.Minute})
	if err := workflow.ExecuteActivity(a, step).Get(a, nil); err != nil {
		return err
	}
	return workflow.ExecuteChildWorkflow(ctx, child).Get(ctx, nil)
}

func TestTheReferenceReachesEveryStepAndChild(t *testing.T) {
	const id = "4bf92f3577b34da6a3ce929d0e0e4736"
	tid, _ := trace.TraceIDFromHex(id)
	sid, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	from := trace.ContextWithSpanContext(context.Background(), trace.NewSpanContext(trace.SpanContextConfig{TraceID: tid, SpanID: sid}))

	var s testsuite.WorkflowTestSuite
	s.SetContextPropagators(Propagators())
	s.SetHeader(header(t, from))
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(child)
	env.RegisterActivityWithOptions(step, activity.RegisterOptions{Name: "step"})
	env.ExecuteWorkflow(parent)
	if err := env.GetWorkflowError(); err != nil {
		t.Fatal(err)
	}
	for i := range 4 {
		if got := <-seen; got != id {
			t.Errorf("place %d had reference %q", i, got)
		}
	}
}

func TestNoTraceNoReference(t *testing.T) {
	var s testsuite.WorkflowTestSuite
	s.SetContextPropagators(Propagators())
	env := s.NewTestWorkflowEnvironment()
	env.RegisterWorkflow(child)
	env.RegisterActivityWithOptions(step, activity.RegisterOptions{Name: "step"})
	env.ExecuteWorkflow(child)
	if got := <-seen; got != "" {
		t.Errorf("a task without a request has reference %q", got)
	}
	<-seen
}

// header is what a client that starts a task under this trace would send.
func header(t *testing.T, ctx context.Context) *commonpb.Header {
	t.Helper()
	h := &commonpb.Header{Fields: map[string]*commonpb.Payload{}}
	if err := (Trace{}).Inject(ctx, headerWriter{h}); err != nil {
		t.Fatal(err)
	}
	return h
}

type headerWriter struct{ h *commonpb.Header }

func (w headerWriter) Set(k string, v *commonpb.Payload) { w.h.Fields[k] = v }
