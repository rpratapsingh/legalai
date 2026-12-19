package temporalx

import (
	"context"
	"testing"
	"time"
)

func TestBeatsUntilStopped(t *testing.T) {
	beats := make(chan struct{}, 1000)
	stop := keep(context.Background(), time.Millisecond, func() { beats <- struct{}{} })
	for range 5 {
		select {
		case <-beats:
		case <-time.After(5 * time.Second):
			t.Fatal("no sign of life during a slow step")
		}
	}
	stop()
	n := len(beats)
	time.Sleep(10 * time.Millisecond)
	if len(beats) != n {
		t.Error("still reporting after the step ended")
	}
}
