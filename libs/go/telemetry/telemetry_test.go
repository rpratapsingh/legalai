package telemetry

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

func scrape(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	Metrics().ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	b, err := io.ReadAll(w.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRequestsAreCountedByPatternOnly(t *testing.T) {
	defer Start(context.Background(), "test")()
	r := chi.NewRouter()
	r.Use(HTTP)
	r.Get("/v1/projects/{id}/wall-targets", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	r.Get("/v1/stream", func(w http.ResponseWriter, _ *http.Request) {
		if err := http.NewResponseController(w).Flush(); err != nil {
			t.Errorf("a stream cannot flush any more: %v", err)
		}
	})
	for _, path := range []string{"/v1/projects/zanzibar-7/wall-targets?name=zanzibar", "/v1/stream", "/zanzibar"} {
		r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", path, nil))
	}
	r.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("ZANZIBAR", "/v1/stream", nil))
	got := scrape(t)
	for _, want := range []string{`code="418",method="GET",route="/v1/projects/{id}/wall-targets"`, `code="200",method="GET",route="/v1/stream"`, `code="404",method="GET",route="none"`, `method="other"`} {
		if !strings.Contains(got, want) {
			t.Errorf("not measured: %s", want)
		}
	}
	if strings.Contains(strings.ToLower(got), "zanzibar") {
		t.Error("an address became a label")
	}
}

type answers struct {
	healthpb.UnimplementedHealthServer
	trace trace.TraceID
}

func (a *answers) Check(ctx context.Context, in *healthpb.HealthCheckRequest) (*healthpb.HealthCheckResponse, error) {
	a.trace = trace.SpanContextFromContext(ctx).TraceID()
	if in.Service != "" {
		return nil, status.Error(codes.NotFound, "zanzibar is not here")
	}
	return &healthpb.HealthCheckResponse{}, nil
}

func TestATraceGoesFromOneServiceToTheNext(t *testing.T) {
	defer Start(context.Background(), "test")()
	l := bufconn.Listen(1 << 16)
	g, a := grpc.NewServer(grpc.StatsHandler(RPC{})), &answers{}
	healthpb.RegisterHealthServer(g, a)
	go func() { _ = g.Serve(l) }()
	defer g.Stop()
	c, err := grpc.NewClient("passthrough:///x", grpc.WithStatsHandler(RPC{Client: true}), grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return l.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx, span := tracer().Start(context.Background(), "start")
	if _, err := healthpb.NewHealthClient(c).Check(ctx, &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatal(err)
	}
	if a.trace != span.SpanContext().TraceID() {
		t.Errorf("the next service has trace %s, not %s", a.trace, span.SpanContext().TraceID())
	}
	_, _ = healthpb.NewHealthClient(c).Check(ctx, &healthpb.HealthCheckRequest{Service: "zanzibar"})
	g.GracefulStop() // the server's own numbers are complete after this
	got := scrape(t)
	for _, want := range []string{`code="OK",method="/grpc.health.v1.Health/Check",side="client"`, `code="NotFound",method="/grpc.health.v1.Health/Check",side="server"`} {
		if !strings.Contains(got, want) {
			t.Errorf("not measured: %s", want)
		}
	}
	if strings.Contains(got, "zanzibar") {
		t.Error("a message became a label")
	}

	var out bytes.Buffer
	slog.New(withTrace{slog.NewJSONHandler(&out, nil)}).With("a", "b").InfoContext(ctx, "x")
	if !strings.Contains(out.String(), span.SpanContext().TraceID().String()) {
		t.Errorf("the log line has no trace: %s", out.String())
	}
	Step("Read", "ok", time.Second)
	if !strings.Contains(scrape(t), `legalai_step_seconds_count{outcome="ok",step="Read"} 1`) {
		t.Error("a step was not measured")
	}
}

func TestEveryRequestGetsAReferenceAndOneLogLine(t *testing.T) {
	defer Start(context.Background(), "test")()
	var out bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(withTrace{slog.NewJSONHandler(&out, nil)}))
	defer slog.SetDefault(before)
	var inside string
	r := chi.NewRouter()
	r.Use(HTTP)
	r.Get("/v1/people/{id}", func(w http.ResponseWriter, r *http.Request) {
		inside = Reference(r.Context())
		w.WriteHeader(http.StatusServiceUnavailable)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/v1/people/zanzibar@firm.test?name=zanzibar", nil))
	got := w.Header().Get(ReferenceHeader)
	if len(got) != 32 || got != inside {
		t.Errorf("the browser got reference %q, the handler %q", got, inside)
	}
	line := out.String()
	for _, want := range []string{`"msg":"request"`, `"route":"/v1/people/{id}"`, `"status":503`, `"level":"ERROR"`, `"trace":"` + got + `"`} {
		if !strings.Contains(line, want) {
			t.Errorf("the log line lacks %s: %s", want, line)
		}
	}
	if strings.Contains(line, "zanzibar") {
		t.Errorf("the address reached the log: %s", line)
	}
	w = httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/v1/people/x", nil))
	if w.Header().Get(ReferenceHeader) == got {
		t.Error("two requests share a reference")
	}
}
