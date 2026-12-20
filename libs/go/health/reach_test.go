package health

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestReachTriesAgainAfterAShortGap(t *testing.T) {
	tries := 0
	err := reach(t.Context(), "the job queue", time.Minute, time.Millisecond, func(context.Context) error {
		if tries++; tries < 4 {
			return errors.New("no such host")
		}
		return nil
	})
	if err != nil || tries != 4 {
		t.Fatalf("got %v after %d tries", err, tries)
	}
}

func TestReachGivesUpAndSaysWhy(t *testing.T) {
	err := reach(t.Context(), "the job queue", 20*time.Millisecond, time.Millisecond, func(context.Context) error { return errors.New("no such host") })
	if err == nil || !strings.Contains(err.Error(), "the job queue") || !strings.Contains(err.Error(), "no such host") {
		t.Fatalf("got %v", err)
	}
}

func TestReachStopsWhenTheServiceIsToldToStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	began := time.Now()
	err := reach(ctx, "the job queue", time.Minute, 30*time.Second, func(context.Context) error { cancel(); return errors.New("no such host") })
	if err == nil || time.Since(began) > 5*time.Second {
		t.Fatalf("got %v after %s", err, time.Since(began))
	}
}
