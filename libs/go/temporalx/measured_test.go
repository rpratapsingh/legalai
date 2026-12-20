package temporalx

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"go.temporal.io/sdk/temporal"
)

func TestHowAStepEnded(t *testing.T) {
	for want, err := range map[string]error{"ok": nil, "again": errors.New("away"), "ended": fmt.Errorf("x: %w", temporal.NewNonRetryableApplicationError("bad file", "BadFile", nil))} {
		if got := outcome(err); got != want {
			t.Errorf("%v: %s, want %s", err, got, want)
		}
	}
	if outcome(context.Canceled) != "ended" || outcome(temporal.NewApplicationError("busy", "Busy")) != "again" {
		t.Error("a stopped step is over, and a busy one is tried again")
	}
}
