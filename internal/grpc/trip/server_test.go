package trip

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/metric/noop"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/middleware"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/addposition"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/create"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/finish"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/get"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/listpositions"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/watchpositions"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/positions"
)

func TestMain(m *testing.M) { goleak.VerifyTestMain(m) }

type fixture struct {
	ctx           context.Context
	client        tripv1.TripServiceClient
	health        healthv1.HealthClient
	create        *MocktripCreator
	get           *MocktripOperator
	finish        *MocktripOperator
	positions     *MockpositionUsecase
	subscriptions *positions.Subscriptions
	watcher       *watchpositions.Handler
	spans         *tracetest.SpanRecorder
}

func start(t *testing.T) fixture {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	ctrl := gomock.NewController(t)
	f := fixture{
		ctx: ctx, create: NewMocktripCreator(ctrl), get: NewMocktripOperator(ctrl),
		finish: NewMocktripOperator(ctrl), positions: NewMockpositionUsecase(ctrl),
		subscriptions: positions.NewSubscriptions(2), spans: tracetest.NewSpanRecorder(),
	}
	f.watcher = watchpositions.New(positions.WithSubscriptions(nil, f.get, f.subscriptions))
	t.Cleanup(f.subscriptions.Close)
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(f.spans))
	t.Cleanup(func() {
		if err := tp.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	})
	interceptors, err := middleware.New(slog.New(slog.NewTextHandler(io.Discard, nil)),
		tp, noop.NewMeterProvider(), propagation.TraceContext{})
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer(interceptors...)
	tripv1.RegisterTripServiceServer(server, &Server{
		RPCCreate: create.New(f.create), RPCGet: get.New(f.get), RPCFinish: finish.New(f.finish),
		RPCAddPosition: addposition.New(f.positions), RPCListPositions: listpositions.New(f.positions),
		RPCWatchPositions: f.watcher,
	})
	healthv1.RegisterHealthServer(server, health.NewServer())
	listener := bufconn.Listen(1 << 20)
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Stop()
		if err := <-stopped; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	})
	conn, err := grpc.NewClient("passthrough:///test", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := conn.Close(); err != nil {
			t.Error(err)
		}
	})
	f.client = tripv1.NewTripServiceClient(conn)
	f.health = healthv1.NewHealthClient(conn)
	return f
}

func TestHealthStatuses(t *testing.T) {
	f := start(t)
	response, err := f.health.Check(f.ctx, &healthv1.HealthCheckRequest{})
	if err != nil || response.GetStatus() != healthv1.HealthCheckResponse_SERVING {
		t.Fatalf("health check: %v, %v", response, err)
	}
	_, err = f.health.Check(f.ctx, &healthv1.HealthCheckRequest{Service: "unknown"})
	if status.Code(err) != codes.NotFound {
		t.Fatalf("unknown service: %v", err)
	}
}

func TestTripRPCs(t *testing.T) {
	f := start(t)
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	params := model.CreateTripParams{UserID: uuid.New(), DriverID: uuid.New(), Price: 750}
	active := model.Trip{
		ID: uuid.New(), UserID: params.UserID, DriverID: params.DriverID, Price: params.Price,
		Status: domain.StatusActive, StartedAt: now,
	}
	finished := active
	finished.Status, finished.FinishedAt = domain.StatusCompleted, &now
	point := model.Position{TripID: active.ID, Latitude: 40, Longitude: 15, RecordedAt: now}
	saved := point
	saved.ID = 42
	createReq := &tripv1.CreateTripRequest{
		UserId: params.UserID.String(), DriverId: params.DriverID.String(),
		Price: params.Price, StartPoint: &tripv1.Coordinates{}, EndPoint: &tripv1.Coordinates{},
	}
	getReq := &tripv1.GetTripRequest{TripId: active.ID.String()}
	finishReq := &tripv1.FinishTripRequest{TripId: active.ID.String()}
	addReq := &tripv1.AddPositionRequest{
		TripId: active.ID.String(), RecordedAt: timestamppb.New(now),
		Coordinates: &tripv1.Coordinates{Latitude: point.Latitude, Longitude: point.Longitude},
	}
	listReq := &tripv1.ListPositionsRequest{TripId: active.ID.String()}

	operations := []struct {
		name    string
		call    func() (proto.Message, error)
		invalid func() error
		expect  func(error)
		want    proto.Message
		domain  []error
	}{
		{
			name: "create", call: func() (proto.Message, error) { return f.client.CreateTrip(f.ctx, createReq) },
			invalid: func() error { _, err := f.client.CreateTrip(f.ctx, &tripv1.CreateTripRequest{}); return err },
			expect:  func(err error) { f.create.EXPECT().Execute(gomock.Any(), params).Return(active, err) },
			want:    convert.Trip(active), domain: []error{domain.ErrDriverBusy},
		},
		{
			name: "get", call: func() (proto.Message, error) { return f.client.GetTrip(f.ctx, getReq) },
			invalid: func() error { _, err := f.client.GetTrip(f.ctx, &tripv1.GetTripRequest{}); return err },
			expect:  func(err error) { f.get.EXPECT().Execute(gomock.Any(), active.ID).Return(active, err) },
			want:    convert.Trip(active), domain: []error{domain.ErrTripNotFound},
		},
		{
			name: "finish", call: func() (proto.Message, error) { return f.client.FinishTrip(f.ctx, finishReq) },
			invalid: func() error { _, err := f.client.FinishTrip(f.ctx, &tripv1.FinishTripRequest{}); return err },
			expect:  func(err error) { f.finish.EXPECT().Execute(gomock.Any(), active.ID).Return(finished, err) },
			want:    convert.Trip(finished), domain: []error{domain.ErrTripNotFound, domain.ErrTripCompleted},
		},
		{
			name: "add position", call: func() (proto.Message, error) { return f.client.AddPosition(f.ctx, addReq) },
			invalid: func() error {
				_, err := f.client.AddPosition(f.ctx, &tripv1.AddPositionRequest{TripId: active.ID.String()})
				return err
			},
			expect: func(err error) { f.positions.EXPECT().Save(gomock.Any(), point).Return(saved, err) },
			want:   convert.Position(saved), domain: []error{domain.ErrTripNotFound, domain.ErrTripCompleted},
		},
		{
			name: "list positions", call: func() (proto.Message, error) { return f.client.ListPositions(f.ctx, listReq) },
			invalid: func() error { _, err := f.client.ListPositions(f.ctx, &tripv1.ListPositionsRequest{}); return err },
			expect: func(err error) {
				f.positions.EXPECT().List(gomock.Any(), active.ID).Return([]model.Position{saved}, err)
			},
			want:   &tripv1.ListPositionsResponse{Positions: []*tripv1.Position{convert.Position(saved)}},
			domain: []error{domain.ErrTripNotFound},
		},
	}
	codesByError := map[error]codes.Code{
		domain.ErrDriverBusy: codes.AlreadyExists, domain.ErrTripNotFound: codes.NotFound, domain.ErrTripCompleted: codes.FailedPrecondition,
	}
	internalError := errors.New("database details")
	for _, op := range operations {
		t.Run(op.name, func(t *testing.T) {
			op.expect(nil)
			got, err := op.call()
			if err != nil || !proto.Equal(got, op.want) {
				t.Fatalf("rpc result = %v, error = %v", got, err)
			}
			assertCode(t, op.invalid(), codes.InvalidArgument)
			for _, cause := range op.domain {
				op.expect(fmt.Errorf("wrapped: %w", cause))
				_, err := op.call()
				assertCode(t, err, codesByError[cause])
			}
			op.expect(internalError)
			_, err = op.call()
			assertCode(t, err, codes.Internal)
			if status.Convert(err).Message() == internalError.Error() {
				t.Fatal("private details returned to the caller")
			}
		})
	}
}

func assertCode(t *testing.T, err error, want codes.Code) {
	t.Helper()
	if status.Code(err) != want {
		t.Fatalf("rpc error = %v, want %s", err, want)
	}
}
