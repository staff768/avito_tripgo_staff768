package retry

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
)

func testPolicy(t *testing.T) *Policy {
	t.Helper()
	p, err := New(config.Retry{MaxAttempts: 3, Initial: 100 * time.Millisecond, Multiplier: 2, Jitter: 0.2, Max: time.Second}, slog.Default(), noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBackoff(t *testing.T) {
	p := testPolicy(t)
	for i, ms := range []time.Duration{100, 200, 400, 800, 1000, 1000} {
		base := ms * time.Millisecond
		if got := p.delay(i, 0.5); got != base {
			t.Fatalf("delay %d = %s, want %s", i, got, base)
		}
		low, high := base*8/10, min(base*12/10, time.Second)
		if p.delay(i, 0) != low || p.delay(i, 1) != high {
			t.Fatalf("jitter bounds at attempt %d", i)
		}
		for j := range 101 {
			if got := p.delay(i, float64(j)/100); got < low || got > high {
				t.Fatalf("delay %s outside [%s, %s]", got, low, high)
			}
		}
	}
}

func TestRetryAttempts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		retry   bool
		success int
		calls   int
	}{
		{"permanent", false, 0, 1}, {"exhausted", true, 0, 3}, {"recovered", true, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				p := testPolicy(t)
				failure := errors.New("failed")
				start := time.Now()
				calls := 0
				err := p.Do(t.Context(), "test", func(context.Context) error {
					calls++
					if calls == tc.success {
						return nil
					}
					return failure
				}, func(error) (time.Duration, bool) { return Backoff, tc.retry })
				if calls != tc.calls || errors.Is(err, failure) != (tc.success == 0) {
					t.Fatalf("calls=%d err=%v", calls, err)
				}
				if tc.calls == 3 && (time.Since(start) < 240*time.Millisecond || time.Since(start) > 360*time.Millisecond) {
					t.Fatalf("elapsed %s", time.Since(start))
				}
			})
		})
	}
}

func TestCancelDuringBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := testPolicy(t)
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		start := time.Now()
		go func() {
			done <- p.Do(ctx, "test", func(context.Context) error { return context.DeadlineExceeded }, func(error) (time.Duration, bool) { return time.Hour, true })
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) || time.Since(start) != 0 {
			t.Fatalf("cancel: %v after %v", err, time.Since(start))
		}
	})
}

func TestTotalDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		p := testPolicy(t)
		start := time.Now()
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		calls := 0
		err := p.Do(ctx, "test", func(ctx context.Context) error {
			calls++
			<-ctx.Done()
			return ctx.Err()
		}, func(error) (time.Duration, bool) { return Backoff, true })
		if calls != 3 || !errors.Is(err, context.DeadlineExceeded) || time.Since(start) != time.Second {
			t.Fatalf("calls=%d elapsed=%v err=%v", calls, time.Since(start), err)
		}
	})
}
