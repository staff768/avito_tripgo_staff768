package push

import (
	"context"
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

	pushv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/push/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type Gateway struct {
	conn       *grpc.ClientConn
	client     pushv1.PushServiceClient
	timeout    time.Duration
	tracer     trace.Tracer
	duration   metric.Float64Histogram
	propagator propagation.TextMapPropagator
}

func New(address string, timeout time.Duration, tp trace.TracerProvider, mp metric.MeterProvider, propagator propagation.TextMapPropagator) (*Gateway, error) {
	duration, err := mp.Meter("tripgo/push").Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create push rpc histogram: %w", err)
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDisableRetry())
	if err != nil {
		return nil, fmt.Errorf("create push grpc client: %w", err)
	}
	return &Gateway{
		conn: conn, client: pushv1.NewPushServiceClient(conn), timeout: timeout,
		tracer: tp.Tracer("tripgo/push"), duration: duration, propagator: propagator,
	}, nil
}

func (g *Gateway) RequestPosition(ctx context.Context, trip model.StaleTrip) error {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()
	method := attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName)
	ctx, span := g.tracer.Start(ctx, "push.request_position", trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(method))
	defer span.End()
	carrier := propagation.MapCarrier{}
	g.propagator.Inject(ctx, carrier)
	for key, value := range carrier {
		ctx = metadata.AppendToOutgoingContext(ctx, key, value)
	}
	start := time.Now()
	_, err := g.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId: uuid.NewString(), RecipientId: trip.DriverID.String(),
		Kind: pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data: map[string]string{"trip_id": trip.ID.String()},
	})
	code := status.Code(err)
	codeAttr := attribute.Int("rpc.grpc.status_code", int(code))
	g.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(method, codeAttr))
	span.SetAttributes(codeAttr)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, code.String())
		return fmt.Errorf("push grpc SendPush (%s): %w", code, err)
	}
	return nil
}

func (g *Gateway) Close() error { return g.conn.Close() }
