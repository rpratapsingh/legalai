package temporalx

import (
	"context"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"go.temporal.io/sdk/converter"
	"go.temporal.io/sdk/workflow"
)

// traceHeader carries the request's trace into a long task and each of its steps,
// so their log lines and model calls keep the reference the lawyer was given.
// It holds a W3C traceparent: IDs only, never anything about the work.
const traceHeader = "legalai-trace"

type traceKey struct{}

// Trace passes the trace from whoever starts a task to every step of it, also to
// child tasks and to the Python document reader.
type Trace struct{}

// Propagators belong on every Temporal client, the one that starts tasks too.
func Propagators() []workflow.ContextPropagator { return []workflow.ContextPropagator{Trace{}} }

var w3c = propagation.TraceContext{}

func write(w workflow.HeaderWriter, parent string) error {
	if parent == "" {
		return nil
	}
	p, err := converter.GetDefaultDataConverter().ToPayload(parent)
	if err != nil {
		return err
	}
	w.Set(traceHeader, p)
	return nil
}

func read(r workflow.HeaderReader) string {
	p, ok := r.Get(traceHeader)
	if !ok {
		return ""
	}
	var parent string
	if converter.GetDefaultDataConverter().FromPayload(p, &parent) != nil {
		return ""
	}
	return parent
}

func (Trace) Inject(ctx context.Context, w workflow.HeaderWriter) error {
	c := propagation.MapCarrier{}
	w3c.Inject(ctx, c)
	return write(w, c["traceparent"])
}

func (Trace) Extract(ctx context.Context, r workflow.HeaderReader) (context.Context, error) {
	parent := read(r)
	if parent == "" {
		return ctx, nil
	}
	return w3c.Extract(ctx, propagation.MapCarrier{"traceparent": parent}), nil
}

// InjectFromWorkflow passes the traceparent on as it came: a workflow must not start spans.
func (Trace) InjectFromWorkflow(ctx workflow.Context, w workflow.HeaderWriter) error {
	parent, _ := ctx.Value(traceKey{}).(string)
	return write(w, parent)
}

func (Trace) ExtractToWorkflow(ctx workflow.Context, r workflow.HeaderReader) (workflow.Context, error) {
	if parent := read(r); parent != "" {
		return workflow.WithValue(ctx, traceKey{}, parent), nil
	}
	return ctx, nil
}

// Reference gives a workflow's reference for its own log lines, or "".
func Reference(ctx workflow.Context) string {
	parent, _ := ctx.Value(traceKey{}).(string)
	s := trace.SpanContextFromContext(w3c.Extract(context.Background(), propagation.MapCarrier{"traceparent": parent}))
	if !s.HasTraceID() {
		return ""
	}
	return s.TraceID().String()
}
