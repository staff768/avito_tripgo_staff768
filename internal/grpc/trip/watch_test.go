package trip

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	grpcmeta "google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

func TestWatchBroadcastFinishAndTrace(t *testing.T) {
	f := start(t)
	id := uuid.New()
	req := &tripv1.WatchTripPositionsRequest{TripId: id.String()}
	f.get.EXPECT().Execute(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusActive}, nil).Times(2)
	ctx := grpcmeta.AppendToOutgoingContext(f.ctx, "traceparent", "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01",
		"tracestate", "test=stream")
	first := subscribe(t, f, ctx, req)
	second := subscribe(t, f, f.ctx, req)
	point := model.Position{ID: 1, TripID: id, Latitude: 59, Longitude: 30, RecordedAt: time.Now().UTC()}
	f.subscriptions.Publish(point)
	f.subscriptions.TripFinished(id)
	checkPoint(t, first, point)
	checkPoint(t, second, point)
	expectEOF(t, first)
	expectEOF(t, second)

	for _, span := range f.spans.Ended() {
		if span.SpanContext().TraceID().String() == "0123456789abcdef0123456789abcdef" &&
			span.Parent().SpanID().String() == "0123456789abcdef" && span.Parent().IsRemote() &&
			span.SpanContext().TraceState().Get("test") == "stream" &&
			span.Name() == tripv1.TripService_WatchTripPositions_FullMethodName {
			return
		}
	}
	t.Fatal("stream did not continue W3C trace")
}

func TestWatchClosingAndErrors(t *testing.T) {
	f := start(t)
	id := uuid.New()
	req := &tripv1.WatchTripPositionsRequest{TripId: id.String()}
	f.get.EXPECT().Execute(gomock.Any(), id).Return(model.Trip{}, domain.ErrTripNotFound)
	expectWatchCode(t, f, req, codes.NotFound)
	f.get.EXPECT().Execute(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusCompleted}, nil)
	expectWatchCode(t, f, req, codes.FailedPrecondition)
	expectWatchCode(t, f, &tripv1.WatchTripPositionsRequest{TripId: "invalid"}, codes.InvalidArgument)

	f.get.EXPECT().Execute(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusActive}, nil).Times(2)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	cancelled := subscribe(t, f, ctx, req)
	cancel()
	if _, err := cancelled.Recv(); status.Code(err) != codes.Canceled {
		t.Fatalf("cancelled stream: %v", err)
	}

	active := subscribe(t, f, f.ctx, req)
	f.subscriptions.Close()
	expectEOF(t, active)
	expectWatchCode(t, f, req, codes.Unavailable)
}

func TestWatchSlowSubscriberWithBlockedSend(t *testing.T) {
	f := start(t)
	id := uuid.New()
	req := &tripv1.WatchTripPositionsRequest{TripId: id.String()}
	f.get.EXPECT().Execute(gomock.Any(), id).Return(model.Trip{ID: id, Status: domain.StatusActive}, nil).Times(2)
	fast := subscribe(t, f, f.ctx, req)
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	slow := &blockedPositionStream{
		ctx: ctx, ready: make(chan struct{}), sending: make(chan struct{}), released: make(chan struct{}),
	}
	finished := make(chan error, 1)
	go func() {
		err := f.watcher.WatchTripPositions(req, slow)
		cancel()
		finished <- err
	}()
	waitSignal(t, f, slow.ready)
	point := model.Position{ID: 1, TripID: id, RecordedAt: time.Now().UTC()}
	f.subscriptions.Publish(point)
	waitSignal(t, f, slow.sending)
	checkPoint(t, fast, point)
	for _, id := range []int64{2, 3, 4} {
		point.ID = id
		f.subscriptions.Publish(point)
		checkPoint(t, fast, point)
	}

	select {
	case err := <-finished:
		if status.Code(err) != codes.ResourceExhausted {
			t.Fatalf("slow stream: %v", err)
		}
	case <-f.ctx.Done():
		t.Fatal("slow stream did not close while Send was blocked")
	}
	waitSignal(t, f, slow.released)
	point.ID++
	f.subscriptions.Publish(point)
	checkPoint(t, fast, point)
}

type blockedPositionStream struct {
	grpc.ServerStreamingServer[tripv1.Position]
	ctx      context.Context
	ready    chan struct{}
	sending  chan struct{}
	released chan struct{}
}

func (s *blockedPositionStream) Context() context.Context { return s.ctx }

func (s *blockedPositionStream) SendHeader(grpcmeta.MD) error {
	close(s.ready)
	return nil
}

func (s *blockedPositionStream) Send(*tripv1.Position) error {
	close(s.sending)
	<-s.ctx.Done()
	close(s.released)
	return s.ctx.Err()
}

func waitSignal(t *testing.T, f fixture, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-f.ctx.Done():
		t.Fatal("timed out waiting for stream")
	}
}

func subscribe(t *testing.T, f fixture, ctx context.Context, req *tripv1.WatchTripPositionsRequest) grpc.ServerStreamingClient[tripv1.Position] {
	t.Helper()
	stream, err := f.client.WatchTripPositions(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Header(); err != nil {
		t.Fatal(err)
	}
	return stream
}

func checkPoint(t *testing.T, stream grpc.ServerStreamingClient[tripv1.Position], expected model.Position) {
	t.Helper()
	point, err := stream.Recv()
	if err != nil || !proto.Equal(point, convert.Position(expected)) {
		t.Fatalf("point=%v expected=%v err=%v", point, expected, err)
	}
}

func expectEOF(t *testing.T, stream grpc.ServerStreamingClient[tripv1.Position]) {
	t.Helper()
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("closed stream: %v", err)
	}
}

func expectWatchCode(t *testing.T, f fixture, req *tripv1.WatchTripPositionsRequest, code codes.Code) {
	t.Helper()
	stream, err := f.client.WatchTripPositions(f.ctx, req)
	if err == nil {
		_, err = stream.Recv()
	}
	if status.Code(err) != code {
		t.Fatalf("WatchTripPositions: %v, want %s", err, code)
	}
}
