// Package health tells the cluster whether a copy of a service may get work.
package health

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"time"

	"legalai.local/legalai/libs/go/telemetry"
)

// Ready is called once, when the service has finished starting. It answers on
// HEALTH_ADDR, which no route from outside leads to. When ctx ends the copy says
// it is not ready, so no new work arrives while it finishes what it has.
//
// It does not look at the database or other services. If it did, one short
// outage would take every copy out of use at the same moment.
func Ready(ctx context.Context) {
	addr := os.Getenv("HEALTH_ADDR")
	if addr == "" {
		return
	}
	s := &http.Server{Addr: addr, Handler: handler(ctx), ReadHeaderTimeout: 2 * time.Second}
	go func() {
		if err := s.ListenAndServe(); err != nil {
			slog.Error("the health check stopped", "error", err.Error())
		}
	}()
}

func handler(ctx context.Context) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /livez", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	m.Handle("GET /metrics", telemetry.Metrics())
	m.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if ctx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	})
	return m
}
