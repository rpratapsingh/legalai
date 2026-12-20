package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
)

// RPC measures calls between services and carries the trace from one to the next.
// It never looks at what a call holds.
type RPC struct{ Client bool }

type rpcKey struct{}
type rpcCall struct{ method string }

type carrier struct{ metadata.MD }

func (c carrier) Get(k string) string {
	if v := c.MD.Get(k); len(v) > 0 {
		return v[0]
	}
	return ""
}
func (c carrier) Set(k, v string) { c.MD.Set(k, v) }
func (c carrier) Keys() (out []string) {
	for k := range c.MD {
		out = append(out, k)
	}
	return out
}

func (h RPC) TagRPC(ctx context.Context, i *stats.RPCTagInfo) context.Context {
	kind := trace.SpanKindServer
	if h.Client {
		kind = trace.SpanKindClient
	} else if md, ok := metadata.FromIncomingContext(ctx); ok {
		ctx = otel.GetTextMapPropagator().Extract(ctx, carrier{md})
	}
	ctx, _ = tracer().Start(ctx, i.FullMethodName, trace.WithSpanKind(kind))
	if h.Client {
		md, ok := metadata.FromOutgoingContext(ctx)
		if ok {
			md = md.Copy()
		} else {
			md = metadata.MD{}
		}
		otel.GetTextMapPropagator().Inject(ctx, carrier{md})
		ctx = metadata.NewOutgoingContext(ctx, md)
	}
	return context.WithValue(ctx, rpcKey{}, rpcCall{i.FullMethodName})
}

func (h RPC) HandleRPC(ctx context.Context, s stats.RPCStats) {
	end, ok := s.(*stats.End)
	if !ok {
		return
	}
	call, _ := ctx.Value(rpcKey{}).(rpcCall)
	side := "server"
	if h.Client {
		side = "client"
	}
	code := status.Code(end.Error)
	calls.WithLabelValues(side, call.method, code.String()).Observe(end.EndTime.Sub(end.BeginTime).Seconds())
	span := trace.SpanFromContext(ctx)
	if end.Error != nil {
		span.SetStatus(codes.Error, code.String()) // the code only; a message could say more
	}
	span.End(trace.WithTimestamp(end.EndTime))
}

func (RPC) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }
func (RPC) HandleConn(context.Context, stats.ConnStats)                       {}

// Step measures one step of a long job. Outcome is "ok", "again" for one that is
// tried again, or "ended" for one that is not.
func Step(name, outcome string, took time.Duration) {
	steps.WithLabelValues(name, outcome).Observe(took.Seconds())
}
