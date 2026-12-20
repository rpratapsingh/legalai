package signin

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// pace limits how many requests one person makes, so that a broken script or a
// stolen session cannot slow everyone down. Each copy of core counts by itself,
// so the real limit is up to this many times the number of copies.
type pace struct {
	perMinute float64
	mu        sync.Mutex
	people    map[uuid.UUID]*bucket
	swept     time.Time
}

type bucket struct {
	left float64
	at   time.Time
}

func newPace(perMinute int) *pace {
	return &pace{perMinute: float64(perMinute), people: map[uuid.UUID]*bucket{}}
}

// allow fills up steadily and lets short bursts through, such as opening a page.
func (p *pace) allow(person uuid.UUID, now time.Time) bool {
	if p == nil || p.perMinute <= 0 {
		return true
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if now.Sub(p.swept) > time.Minute { // whoever was away for a minute starts full again anyway
		for id, b := range p.people {
			if now.Sub(b.at) > time.Minute {
				delete(p.people, id)
			}
		}
		p.swept = now
	}
	b := p.people[person]
	if b == nil {
		b = &bucket{left: p.perMinute, at: now}
		p.people[person] = b
	}
	b.left = min(p.perMinute, b.left+now.Sub(b.at).Minutes()*p.perMinute)
	b.at = now
	if b.left < 1 {
		return false
	}
	b.left--
	return true
}
