//go:generate go tool mockgen -destination mocks_test.go -package push github.com/staff768/avito_tripgo_staff768/internal/generated/push/v1 PushServiceClient

package push

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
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

func TestRequestPosition(t *testing.T) {
	for _, code := range []codes.Code{codes.OK, codes.Unavailable, codes.DeadlineExceeded, codes.ResourceExhausted} {
		t.Run(code.String(), func(t *testing.T) {
			ctx := t.Context()
			tp := sdktrace.NewTracerProvider()
			t.Cleanup(func() {
				if err := tp.Shutdown(context.WithoutCancel(ctx)); err != nil {
					t.Error(err)
				}
			})
			cfg := &config.Config{PushGRPCAddr: "localhost:9090", PushRequestTimeout: time.Second, PushRateLimitRPS: 10, PushRateLimitBurst: 1, Breaker: config.Breaker{Failures: 2}}
			policy, err := retry.New(config.Retry{MaxAttempts: 1}, slog.Default(), noop.NewMeterProvider())
			if err != nil {
				t.Fatal(err)
			}
			gateway, err := New(cfg, policy, tp, noop.NewMeterProvider(), propagation.TraceContext{})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := gateway.Close(); err != nil {
					t.Error(err)
				}
			})
			client := NewMockPushServiceClient(gomock.NewController(t))
			gateway.client = client
			trip := model.StaleTrip{ID: uuid.New(), DriverID: uuid.New()}
			client.EXPECT().SendPush(gomock.Any(), gomock.Any(), gomock.Any()).DoAndReturn(
				func(ctx context.Context, req *pushv1.SendPushRequest, _ ...grpc.CallOption) (*pushv1.SendPushResponse, error) {
					md, _ := metadata.FromOutgoingContext(ctx)
					if _, ok := ctx.Deadline(); !ok || len(md.Get("traceparent")) != 1 {
						t.Fatal("missing deadline or trace context")
					}
					if _, err := uuid.Parse(req.GetRequestId()); err != nil ||
						req.GetRecipientId() != trip.DriverID.String() || req.GetData()["trip_id"] != trip.ID.String() ||
						req.GetKind() != pushv1.PushKind_PUSH_KIND_REQUEST_POSITION {
						t.Fatalf("unexpected push: %v", req)
					}
					return &pushv1.SendPushResponse{}, status.Error(code, "push result")
				},
			)
			if err := gateway.RequestPosition(ctx, trip); status.Code(err) != code {
				t.Fatalf("push error = %v, want %s", err, code)
			}
		})
	}
}
