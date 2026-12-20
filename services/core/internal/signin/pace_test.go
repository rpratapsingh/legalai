package signin

import (
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestOnePersonCannotTakeEveryonesTurn(t *testing.T) {
	p, now := newPace(60), time.Now()
	busy, calm := uuid.New(), uuid.New()
	through := 0
	for range 100 {
		if p.allow(busy, now) {
			through++
		}
	}
	if through != 60 || !p.allow(calm, now) {
		t.Errorf("%d of 100 at once went through", through)
	}
	if p.allow(busy, now.Add(500*time.Millisecond)) || !p.allow(busy, now.Add(2*time.Second)) {
		t.Error("it should fill up by one each second")
	}
	p.allow(calm, now.Add(3*time.Minute))
	if len(p.people) != 1 {
		t.Errorf("%d people are still remembered", len(p.people))
	}
	if off := newPace(0); !off.allow(busy, now) {
		t.Error("0 means no limit")
	}
}
