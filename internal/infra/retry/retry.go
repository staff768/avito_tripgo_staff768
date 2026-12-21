package retry

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
)

const Backoff time.Duration = -1

type Policy struct {
	cfg      config.Retry
	logger   *slog.Logger
	attempts metric.Int64Counter
}

func New(cfg config.Retry, logger *slog.Logger, mp metric.MeterProvider) (*Policy, error) {
	attempts, err := mp.Meter("tripgo/retry").Int64Counter("tripgo.retry.attempts")
	if err != nil {
		return nil, fmt.Errorf("create retry counter: %w", err)
	}
	return &Policy{cfg: cfg, logger: logger, attempts: attempts}, nil
}

func (p *Policy) delay(attempt int, random float64) time.Duration {
	ceiling := float64(p.cfg.Max)
	base := min(ceiling, float64(p.cfg.Initial)*math.Pow(p.cfg.Multiplier, float64(attempt)))
	delay := base * (1 + p.cfg.Jitter*(2*random-1))
	if delay >= ceiling {
		return p.cfg.Max
	}
	return time.Duration(delay)
}

func (p *Policy) Do(ctx context.Context, operation string, call func(context.Context) error, classify func(error) (time.Duration, bool)) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		remaining := p.cfg.MaxAttempts - attempt
		attemptCtx, cancel := attemptContext(ctx, remaining)
		err := call(attemptCtx)
		cancel()
		if err == nil {
			p.record(ctx, operation, "success")
			return nil
		}
		delay, retryable := classify(err)
		if !retryable {
			return err
		}
		if remaining <= 1 || ctx.Err() != nil {
			p.record(ctx, operation, "exhausted")
			return err
		}
		if delay == Backoff {
			var random [4]byte
			_, _ = rand.Read(random[:])
			delay = p.delay(attempt, float64(binary.LittleEndian.Uint32(random[:]))/math.MaxUint32)
		}
		p.logger.WarnContext(ctx, "retry outgoing call", "operation", operation, "attempt", attempt+2, "delay", delay, "error", err)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			p.record(ctx, operation, "exhausted")
			return ctx.Err()
		case <-timer.C:
			p.record(ctx, operation, "retry")
		}
	}
}

func attemptContext(ctx context.Context, remaining int) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Deadline(); ok && remaining > 1 {
		return context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
	}
	return context.WithCancel(ctx)
}

func (p *Policy) record(ctx context.Context, operation, outcome string) {
	p.attempts.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("outcome", outcome)))
}
