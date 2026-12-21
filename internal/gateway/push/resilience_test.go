package push

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	pushv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/push/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

func TestBucket(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		limiter, err := newBucket(10, 4, noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		burst := func() {
			var count atomic.Int32
			var wg sync.WaitGroup
			for range 100 {
				wg.Go(func() {
					if limiter.allow(t.Context()) {
						count.Add(1)
					}
				})
			}
			wg.Wait()
			if count.Load() != 4 {
				t.Fatalf("burst %d", count.Load())
			}
		}
		burst()
		for range 10 {
			<-time.After(100 * time.Millisecond)
			if !limiter.allow(t.Context()) || limiter.allow(t.Context()) {
				t.Fatal("expected one token per 100ms")
			}
		}
		<-time.After(time.Minute)
		burst()
	})
}

func TestCircuitBreaker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		circuit, err := newBreaker(config.Breaker{Failures: 2, OpenTimeout: time.Minute, Successes: 2}, noop.NewMeterProvider().Meter("test"))
		if err != nil {
			t.Fatal(err)
		}
		acquire := func() uint64 {
			gen, ok := circuit.acquire(ctx)
			if !ok {
				t.Fatal("unexpected rejection")
			}
			return gen
		}
		failure := status.Error(codes.Unavailable, "down")
		stale := acquire()
		circuit.complete(ctx, acquire(), failure)
		circuit.complete(ctx, acquire(), failure)
		if _, ok := circuit.acquire(ctx); ok || circuit.state != open {
			t.Fatal("expected open")
		}
		<-time.After(time.Minute)
		first, second := acquire(), acquire()
		if _, ok := circuit.acquire(ctx); ok || circuit.state != halfOpen {
			t.Fatal("probe limit exceeded")
		}
		circuit.complete(ctx, first, failure)
		if circuit.complete(ctx, second, nil) {
			t.Fatal("successful concurrent probe reported as failed")
		}
		if _, ok := circuit.acquire(ctx); ok || circuit.state != open {
			t.Fatal("failed probe should reopen")
		}
		<-time.After(time.Minute)
		circuit.complete(ctx, acquire(), nil)
		circuit.complete(ctx, stale, nil)
		if circuit.state != halfOpen {
			t.Fatal("closed early")
		}
		circuit.complete(ctx, acquire(), nil)
		if circuit.state != closed {
			t.Fatal("expected closed")
		}
	})
}

func testGateway(t *testing.T, burst, failures int) (*Gateway, *MockPushServiceClient) {
	t.Helper()
	mp := noop.NewMeterProvider()
	meter := mp.Meter("test")
	limiter, err := newBucket(1, burst, meter)
	if err != nil {
		t.Fatal(err)
	}
	circuit, err := newBreaker(config.Breaker{Failures: failures, Successes: 1, OpenTimeout: time.Minute}, meter)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := retry.New(config.Retry{MaxAttempts: 3, Initial: time.Millisecond, Max: time.Second, Multiplier: 2, Jitter: 0.2}, slog.Default(), mp)
	if err != nil {
		t.Fatal(err)
	}
	client := NewMockPushServiceClient(gomock.NewController(t))
	duration, err := meter.Float64Histogram("duration")
	if err != nil {
		t.Fatal(err)
	}
	return &Gateway{
		client: client, limiter: limiter, breaker: circuit, retries: policy, timeout: 3 * time.Second,
		tracer: tracenoop.NewTracerProvider().Tracer("test"), duration: duration, propagator: propagation.TraceContext{},
	}, client
}

func TestRetryAfter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		gateway, client := testGateway(t, 3, 5)
		start := time.Now()
		var id string
		client.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any()).Times(2).DoAndReturn(
			func(_ context.Context, req *pushv1.SendPushRequest, opts ...grpc.CallOption) (*pushv1.SendPushResponse, error) {
				if id == "" {
					id = req.GetRequestId()
					for _, opt := range opts {
						if header, ok := opt.(grpc.HeaderCallOption); ok {
							*header.HeaderAddr = metadata.Pairs("retry-after", "2")
						}
					}
					return nil, status.Error(codes.ResourceExhausted, "busy")
				}
				if req.GetRequestId() != id || time.Since(start) != 2*time.Second {
					t.Fatalf("retry id=%s elapsed=%v", req.GetRequestId(), time.Since(start))
				}
				return &pushv1.SendPushResponse{}, nil
			},
		)
		if err := gateway.RequestPosition(t.Context(), model.StaleTrip{}); err != nil {
			t.Fatal(err)
		}
	})
}

func TestFastRejections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, trip := t.Context(), model.StaleTrip{}
		gateway, client := testGateway(t, 5, 1)
		client.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.InvalidArgument, "bad request"))
		if err := gateway.RequestPosition(ctx, trip); status.Code(err) != codes.InvalidArgument {
			t.Fatal(err)
		}
		client.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unavailable, "offline"))
		start := time.Now()
		for range 2 {
			if err := gateway.RequestPosition(ctx, trip); !errors.Is(err, errOpen) || time.Since(start) != 0 {
				t.Fatalf("open: %v", err)
			}
		}
		limited, other := testGateway(t, 1, 5)
		other.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any()).Return(nil, status.Error(codes.Unavailable, "offline"))
		if err := limited.RequestPosition(ctx, trip); !errors.Is(err, errThrottled) {
			t.Fatalf("retry bypassed limiter: %v", err)
		}
	})
}
