// Package meter reports what each model call used. A call never waits for it, and
// a report that fails is sent again under the same ID, which core counts once.
package meter

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	corepb "legalai.local/legalai/contracts/gen/go/corev1"
	"legalai.local/legalai/libs/go/telemetry"
	"legalai.local/legalai/libs/go/usage"
)

const (
	most = 20000 // different entries kept while core is away
	size = 500   // entries in one report
)

type line struct {
	who        usage.For
	job, model string
	month      string
}

type Meter struct {
	Core  corepb.UsageServiceClient
	Every time.Duration

	mu      sync.Mutex
	waiting map[line]*corepb.Used
	stop    chan struct{}
	done    chan struct{}
}

func New(core corepb.UsageServiceClient) *Meter {
	m := &Meter{Core: core, Every: 2 * time.Second, waiting: map[line]*corepb.Used{}, stop: make(chan struct{}), done: make(chan struct{})}
	go m.run()
	return m
}

// Add counts one call. Calls for the same matter and job are added together.
func (m *Meter) Add(who usage.For, job, model string, input, output, cached int64) {
	if m == nil {
		return
	}
	now := time.Now().UTC()
	k := line{who, job, model, now.Format(time.DateOnly + "T15")} // by the hour, so a late report still lands on the right day
	m.mu.Lock()
	defer m.mu.Unlock()
	u := m.waiting[k]
	if u == nil {
		if len(m.waiting) >= most {
			telemetry.UsageLost.Inc()
			slog.Error("usage is lost, because core does not take it")
			return
		}
		u = &corepb.Used{FirmId: who.Firm.String(), PersonId: who.Person.String(), MatterId: who.Matter.String(), Job: job, Model: model, At: now.Unix()}
		m.waiting[k] = u
	}
	u.Calls++
	u.InputTokens += input
	u.OutputTokens += output
	u.CachedTokens += cached
}

func (m *Meter) take() []*corepb.Used {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*corepb.Used
	for k, u := range m.waiting {
		if len(out) == size {
			break
		}
		out = append(out, u)
		delete(m.waiting, k)
	}
	return out
}

func (m *Meter) run() {
	defer close(m.done)
	tick := time.NewTicker(m.Every)
	defer tick.Stop()
	var report *corepb.RecordUsageRequest // the one that is being sent, until core has it
	for last := false; ; {
		for {
			if report == nil {
				used := m.take()
				if len(used) == 0 {
					break
				}
				report = &corepb.RecordUsageRequest{ReportId: uuid.NewString(), Used: used}
			}
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, err := m.Core.RecordUsage(ctx, report)
			cancel()
			if err != nil && status.Code(err) != codes.InvalidArgument {
				slog.Warn("usage could not be reported yet")
				break
			}
			if err != nil {
				slog.Error("core refused a usage report")
			}
			report = nil
		}
		if last {
			return
		}
		select {
		case <-tick.C:
		case <-m.stop:
			last = true
		}
	}
}

// Close sends what is left.
func (m *Meter) Close() {
	if m != nil {
		close(m.stop)
		<-m.done
	}
}
