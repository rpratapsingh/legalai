package temporalx

import (
	"context"
	"log/slog"

	"go.temporal.io/sdk/client"

	"legalai.local/legalai/libs/go/health"
)

// Connect waits for Temporal while the service starts. A plain client.Dial
// tries once, so one slow name lookup would end the program.
func Connect(ctx context.Context, addr string) (t client.Client, err error) {
	err = health.Reach(ctx, "Temporal", func(ctx context.Context) error {
		t, err = client.DialContext(ctx, client.Options{HostPort: addr, Logger: slog.Default(), ContextPropagators: Propagators()})
		return err
	})
	return t, err
}
