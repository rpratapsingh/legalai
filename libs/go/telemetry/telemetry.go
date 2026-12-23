// Package telemetry measures the services. Labels are route patterns, names from
// our own code and status codes. An address, a name, a search or an ID never
// becomes a label, because numbers leave the cell and client content must not.
package telemetry

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

var (
	quick = []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30}
	slow  = []float64{.1, .5, 1, 2.5, 5, 10, 30, 60, 300, 1800, 7200}

	requests = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "legalai_http_request_seconds", Help: "Requests from the app, by route pattern.", Buckets: quick}, []string{"method", "route", "code"})
	calls    = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "legalai_rpc_seconds", Help: "Calls between services.", Buckets: quick}, []string{"side", "method", "code"})
	steps    = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "legalai_step_seconds", Help: "Steps of long jobs.", Buckets: slow}, []string{"step", "outcome"})

	// ModelCalls and the rest are filled by the one service that knows.
	ModelCalls    = promauto.NewHistogramVec(prometheus.HistogramOpts{Name: "legalai_model_call_seconds", Help: "Calls to a model.", Buckets: slow}, []string{"job", "model", "outcome"})
	ModelTokens   = promauto.NewCounterVec(prometheus.CounterOpts{Name: "legalai_model_tokens_total", Help: "Tokens read, written and read from the cache."}, []string{"job", "model", "kind"})
	Answers       = promauto.NewCounterVec(prometheus.CounterOpts{Name: "legalai_answers_total", Help: "Finished answers, by how they ended."}, []string{"status"})
	Paragraphs    = promauto.NewCounterVec(prometheus.CounterOpts{Name: "legalai_answer_paragraphs_total", Help: "Paragraphs shown, or removed because a source did not hold."}, []string{"what"})
	SignIns       = promauto.NewCounterVec(prometheus.CounterOpts{Name: "legalai_signins_total", Help: "Sign-ins, by outcome."}, []string{"outcome"})
	UsageLost     = promauto.NewCounter(prometheus.CounterOpts{Name: "legalai_usage_lost_total", Help: "Counts of model use that could not be kept."})
	ErasingLate   = promauto.NewGauge(prometheus.GaugeOpts{Name: "legalai_erasing_late", Help: "Approved deletions that are more than a day overdue."})
	ErasingLooked = promauto.NewGauge(prometheus.GaugeOpts{Name: "legalai_erasing_looked_timestamp_seconds", Help: "When core last looked for overdue deletions."})
)

// Metrics answers on the health port, which no route from outside leads to.
func Metrics() http.Handler { return promhttp.Handler() }

func tracer() trace.Tracer { return otel.Tracer("legalai") }

// Start sets up traces and puts the trace's ID on every log line. Traces are only
// sent when OTEL_EXPORTER_OTLP_ENDPOINT names a collector inside the cell. Call
// the result at the end, to send what is left.
func Start(ctx context.Context, service string) (stop func()) {
	slog.SetDefault(slog.New(withTrace{slog.NewJSONHandler(os.Stdout, nil)}).With("service", service))
	o := []sdktrace.TracerProviderOption{sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", service)))}
	if os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT") != "" {
		send, err := otlptracehttp.New(ctx)
		if err != nil {
			slog.Error("traces cannot be sent", "error", err.Error())
		} else {
			o = append(o, sdktrace.WithBatcher(send), sdktrace.WithSampler(sdktrace.ParentBased(sdktrace.TraceIDRatioBased(share()))))
		}
	}
	p := sdktrace.NewTracerProvider(o...)
	otel.SetTracerProvider(p)
	otel.SetTextMapPropagator(propagation.TraceContext{})
	return func() {
		bye, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = p.Shutdown(bye)
	}
}

// share is the part of requests whose traces are kept: 1 in 10, or
// OTEL_TRACES_SAMPLER_ARG between 0 and 1, which make dev sets to 1 locally.
func share() float64 {
	if v, err := strconv.ParseFloat(os.Getenv("OTEL_TRACES_SAMPLER_ARG"), 64); err == nil && v >= 0 && v <= 1 {
		return v
	}
	return 0.1
}

type withTrace struct{ slog.Handler }

func (h withTrace) Handle(ctx context.Context, r slog.Record) error {
	if s := trace.SpanContextFromContext(ctx); s.HasTraceID() {
		r.AddAttrs(slog.String("trace", s.TraceID().String()))
	}
	return h.Handler.Handle(ctx, r)
}
func (h withTrace) WithAttrs(a []slog.Attr) slog.Handler { return withTrace{h.Handler.WithAttrs(a)} }
func (h withTrace) WithGroup(n string) slog.Handler      { return withTrace{h.Handler.WithGroup(n)} }

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(code int) {
	if r.code == 0 {
		r.code = code
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *recorder) Write(b []byte) (int, error) {
	if r.code == 0 {
		r.code = http.StatusOK
	}
	return r.ResponseWriter.Write(b)
}

// Unwrap lets streams flush and set deadlines through it.
func (r *recorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

// Reference is the ID that follows one request through every service, its long
// tasks and every model call. It is the trace's ID, or empty outside a request.
func Reference(ctx context.Context) string {
	if s := trace.SpanContextFromContext(ctx); s.HasTraceID() {
		return s.TraceID().String()
	}
	return ""
}

// ReferenceHeader gives the browser the request's reference, so a lawyer can quote
// it and support can find every log line of that request.
const ReferenceHeader = "X-Reference"

// HTTP is the first middleware of a chi router. A caller's own trace ID is not
// taken over, because this is where the outside begins. It writes one log line
// for each request: the route pattern, never the address, which can hold a name.
func HTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		began := time.Now()
		ctx, span := tracer().Start(r.Context(), r.Method, trace.WithSpanKind(trace.SpanKindServer), trace.WithNewRoot())
		w.Header().Set(ReferenceHeader, Reference(ctx))
		rec := &recorder{ResponseWriter: w}
		defer func() {
			route := "none"
			if c := chi.RouteContext(ctx); c != nil && c.RoutePattern() != "" {
				route = c.RoutePattern()
			}
			if rec.code == 0 {
				rec.code = http.StatusOK
			}
			requests.WithLabelValues(method(r.Method), route, strconv.Itoa(rec.code)).Observe(time.Since(began).Seconds())
			span.SetName(method(r.Method) + " " + route)
			span.SetAttributes(attribute.Int("http.response.status_code", rec.code))
			if rec.code >= 500 {
				span.SetStatus(codes.Error, "")
			}
			span.End()
			level := slog.LevelInfo
			if rec.code >= 500 {
				level = slog.LevelError
			}
			slog.Log(ctx, level, "request", "method", method(r.Method), "route", route, "status", rec.code, "ms", time.Since(began).Milliseconds())
		}()
		next.ServeHTTP(rec, r.WithContext(ctx))
	})
}

// method keeps invented methods from becoming labels without end.
func method(m string) string {
	switch m {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return m
	}
	return "other"
}
