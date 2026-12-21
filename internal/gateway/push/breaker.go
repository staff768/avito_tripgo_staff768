package push

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
)

const (
	closed   = "closed"
	open     = "open"
	halfOpen = "half-open"
)

var errOpen = errors.New("push circuit breaker open")

type breaker struct {
	mu                          sync.Mutex
	cfg                         config.Breaker
	state                       string
	generation                  uint64
	probeAt                     time.Time
	failures, successes, probes int
	transitions                 metric.Int64Counter
}

func newBreaker(cfg config.Breaker, meter metric.Meter) (*breaker, error) {
	transitions, err := meter.Int64Counter("tripgo.breaker.transitions")
	if err != nil {
		return nil, err
	}
	return &breaker{cfg: cfg, state: closed, transitions: transitions}, nil
}

func (b *breaker) transition(ctx context.Context, next string) {
	b.transitions.Add(ctx, 1, metric.WithAttributes(attribute.String("from", b.state), attribute.String("to", next)))
	b.state = next
	b.generation++
	b.failures, b.successes, b.probes = 0, 0, 0
	if next == open {
		b.probeAt = time.Now().Add(b.cfg.OpenTimeout)
	}
}

func (b *breaker) acquire(ctx context.Context) (uint64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.state == open {
		if time.Now().Before(b.probeAt) {
			return 0, false
		}
		b.transition(ctx, halfOpen)
	}
	if b.state == halfOpen {
		if b.probes+b.successes >= b.cfg.Successes {
			return 0, false
		}
		b.probes++
	}
	return b.generation, true
}

func (b *breaker) complete(ctx context.Context, generation uint64, err error) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if generation != b.generation {
		return b.state == open && transient(err)
	}
	if b.state == halfOpen {
		b.probes--
	}
	if errors.Is(err, errThrottled) || errors.Is(ctx.Err(), context.Canceled) {
		return false
	}
	if transient(err) || (b.state == halfOpen && err != nil) {
		b.failures++
		if b.state == halfOpen || b.failures >= b.cfg.Failures {
			b.transition(ctx, open)
			return true
		}
	} else {
		b.failures = 0
		if b.state == halfOpen {
			b.successes++
			if b.successes >= b.cfg.Successes {
				b.transition(ctx, closed)
			}
		}
	}
	return false
}
