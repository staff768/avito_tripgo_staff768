package push

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	pushv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/push/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type Gateway struct {
	retries    *retry.Policy
	limiter    *bucket
	breaker    *breaker
	conn       *grpc.ClientConn
	client     pushv1.PushServiceClient
	timeout    time.Duration
	tracer     trace.Tracer
	duration   metric.Float64Histogram
	propagator propagation.TextMapPropagator
}

func New(cfg *config.Config, retries *retry.Policy, tp trace.TracerProvider, mp metric.MeterProvider, propagator propagation.TextMapPropagator) (*Gateway, error) {
	meter := mp.Meter("tripgo/push")
	limiter, err := newBucket(cfg.PushRateLimitRPS, cfg.PushRateLimitBurst, meter)
	if err != nil {
		return nil, fmt.Errorf("create push limiter: %w", err)
	}
	circuit, err := newBreaker(cfg.Breaker, meter)
	if err != nil {
		return nil, fmt.Errorf("create push breaker: %w", err)
	}
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push rpc histogram: %w", err)
	}
	conn, err := grpc.NewClient(cfg.PushGRPCAddr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}
	return &Gateway{
		conn: conn, client: pushv1.NewPushServiceClient(conn), timeout: cfg.PushRequestTimeout,
		retries: retries, limiter: limiter, breaker: circuit,
		tracer: tp.Tracer("tripgo/push"), duration: duration, propagator: propagator,
	}, nil
}

func (g *Gateway) RequestPosition(ctx context.Context, trip model.StaleTrip) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	req := &pushv1.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: trip.DriverID.String(),
		Kind: pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": trip.ID.String()},
	}
	return g.retries.Do(ctx, operation, func(attempt context.Context) error {
		generation, ok := g.breaker.acquire(attempt)
		if !ok {
			return errOpen
		}
		if !g.limiter.allow(attempt) {
			g.breaker.complete(attempt, generation, errThrottled)
			return errThrottled
		}
		err := g.send(attempt, req)
		if g.breaker.complete(attempt, generation, err) {
			return errors.Join(err, errOpen)
		}
		return err
	}, classify)
}

func (g *Gateway) send(ctx context.Context, req *pushv1.SendPushRequest) error {
	method := attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName)
	ctx, span := g.tracer.Start(ctx, "push.request_position", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(method))
	defer span.End()
	carrier := propagation.MapCarrier{}
	g.propagator.Inject(ctx, carrier)
	for key, value := range carrier {
		ctx = metadata.AppendToOutgoingContext(ctx, key, value)
	}
	start := time.Now()
	var headers, trailers metadata.MD
	_, err := g.client.SendPush(ctx, req, grpc.Header(&headers), grpc.Trailer(&trailers))
	code := status.Code(err)
	codeAttr := attribute.Int("rpc.grpc.status_code", int(code))
	g.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(method, codeAttr))
	span.SetAttributes(codeAttr)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, code.String())
		return fmt.Errorf("push grpc SendPush (%s): %w", code, withRetryAfter(err, headers, trailers))
	}
	return nil
}

func (g *Gateway) Close() error { return g.conn.Close() }
