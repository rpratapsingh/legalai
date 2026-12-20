package health

import (
	"context"
	"fmt"
	"log/slog"
	"time"
)

// The chart allows a copy 120 seconds to start (startupProbe in services.yaml).
// Giving up before that leaves a clear reason in the log.
const startLimit = 90 * time.Second

// Reach tries until something the service needs answers, so a short gap while a
// copy starts does not end the program. A new copy can need a moment before
// names and network rules work for it. Use it before Ready, never after.
func Reach(ctx context.Context, what string, try func(context.Context) error) error {
	return reach(ctx, what, startLimit, 250*time.Millisecond, try)
}

func reach(ctx context.Context, what string, limit, pause time.Duration, try func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	for {
		err := try(ctx)
		if err == nil {
			return nil
		}
		slog.Warn("not reachable yet", "what", what, "error", err.Error())
		select {
		case <-ctx.Done():
			return fmt.Errorf("could not reach %s: %w", what, err)
		case <-time.After(pause):
		}
		pause = min(pause*2, 5*time.Second)
	}
}
