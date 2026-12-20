package meter

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/usage"
)

// core counts each report once, and loses some answers on the way back.
type core struct {
	mu     sync.Mutex
	fail   int
	seen   map[string]bool
	tokens map[string]int64
	calls  int64
}

func (c *core) RecordUsage(_ context.Context, in *corepb.RecordUsageRequest, _ ...grpc.CallOption) (*corepb.RecordUsageResponse, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.seen[in.ReportId] {
		c.seen[in.ReportId] = true
		for _, u := range in.Used {
			c.tokens[u.FirmId] += u.InputTokens + u.OutputTokens
			c.calls += u.Calls
		}
	}
	if c.fail > 0 {
		c.fail--
		return nil, errors.New("the answer was lost")
	}
	return &corepb.RecordUsageResponse{}, nil
}

func TestEveryCallIsCountedOnce(t *testing.T) {
	c := &core{fail: 3, seen: map[string]bool{}, tokens: map[string]int64{}}
	m := &Meter{Core: c, Every: time.Millisecond, waiting: map[line]*corepb.Used{}, stop: make(chan struct{}), done: make(chan struct{})}
	go m.run()
	a, b := usage.For{Firm: uuid.New(), Person: uuid.New()}, usage.For{Firm: uuid.New(), Person: uuid.New()}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			for range 100 {
				m.Add(a, "drafting", "m", 10, 1, 0)
				m.Add(b, "drafting", "m", 1, 0, 0)
			}
		})
	}
	wg.Wait()
	for c.left() > 0 { // the lost answers are over before it closes
		time.Sleep(time.Millisecond)
		m.Add(b, "drafting", "m", 0, 0, 0)
	}
	m.Close()
	if c.tokens[a.Firm.String()] != 22000 || c.tokens[b.Firm.String()] != 2000 {
		t.Errorf("counted %v", c.tokens)
	}
}

func (c *core) left() int { c.mu.Lock(); defer c.mu.Unlock(); return c.fail }

func TestWithoutAMeterNothingBreaks(t *testing.T) {
	var m *Meter
	m.Add(usage.For{}, "x", "y", 1, 1, 1)
	m.Close()
}
