// Package temporalx holds small helpers for Temporal activities.
package temporalx

import (
	"context"
	"time"

	"go.temporal.io/sdk/activity"
)

// DeadAfter is how long Temporal waits without a sign of life before it gives a
// step to another worker. Use it as the heartbeat timeout with KeepAlive.
const DeadAfter = 30 * time.Second

// KeepAlive says the worker is alive until stop is called, however long one
// model call or batch takes. A slow call still needs its own time limit, because
// this cannot tell slow from stuck.
func KeepAlive(ctx context.Context) (stop func()) {
	return keep(ctx, DeadAfter/5, func() { activity.RecordHeartbeat(ctx) })
}

func keep(ctx context.Context, every time.Duration, beat func()) func() {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	beat()
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				beat()
			}
		}
	}()
	return func() { cancel(); <-done }
}
