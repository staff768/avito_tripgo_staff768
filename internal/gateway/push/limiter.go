package push

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const operation = "push.send"

var errThrottled = errors.New("push rate limit exceeded")

type bucket struct {
	mu                 sync.Mutex
	rps, burst, tokens float64
	last               time.Time
	decisions          metric.Int64Counter
}

func newBucket(rps, burst int, meter metric.Meter) (*bucket, error) {
	decisions, err := meter.Int64Counter("tripgo.ratelimit.decisions")
	if err != nil {
		return nil, err
	}
	return &bucket{rps: float64(rps), burst: float64(burst), tokens: float64(burst), last: time.Now(), decisions: decisions}, nil
}

func (b *bucket) allow(ctx context.Context) bool {
	b.mu.Lock()
	now := time.Now()
	b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rps)
	b.last = now
	allowed := b.tokens >= 1
	result := "throttled"
	if allowed {
		b.tokens--
		result = "allowed"
	}
	b.mu.Unlock()
	b.decisions.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("result", result)))
	return allowed
}
