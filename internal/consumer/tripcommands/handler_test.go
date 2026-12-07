package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	tracenoop "go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/mock/gomock"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

func TestHandleCommand(t *testing.T) {
	ctrl := gomock.NewController(t)
	usecase := NewMockusecase(ctrl)
	writer := NewMockdlqWriter(ctrl)
	handler, err := New(usecase, writer, "trip.commands.v1.dlq", slog.New(slog.NewTextHandler(io.Discard, nil)),
		tracenoop.NewTracerProvider(), noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	id, user, driver := uuid.New(), uuid.New(), uuid.New()
	params := model.CreateTripParams{UserID: user, DriverID: driver, Price: 250, EndLatitude: 30, EndLongitude: 60}
	message := fmt.Sprintf(`{"command_id":%q,"user_id":%q,"driver_id":%q,"price":250,"start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":30,"longitude":60},"issued_at":"2026-09-25T13:00:00Z","future_field":true}`, id, user, driver)
	bad := &kgo.Record{
		Topic: "trip.commands.v1", Key: []byte("example"), Value: []byte("{"), Offset: 18, Partition: 2,
		Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
	}
	writer.EXPECT().Write(gomock.Any(), gomock.Any()).DoAndReturn(func(_ context.Context, record *kgo.Record) error {
		if record.Topic != "trip.commands.v1.dlq" || string(record.Key) != string(bad.Key) || string(record.Value) != string(bad.Value) {
			t.Fatalf("unexpected DLQ record: %+v", record)
		}
		headers := make(map[string]string)
		for _, header := range record.Headers {
			headers[header.Key] = string(header.Value)
		}
		if headers["dlq.original_topic"] != bad.Topic || headers["dlq.original_partition"] != "2" || headers["dlq.original_offset"] != "18" ||
			headers["dlq.reason"] != "invalid_json" || headers["dlq.error"] == "" || headers["content-type"] != "application/json" {
			t.Fatalf("unexpected DLQ headers: %v", headers)
		}
		if _, err := time.Parse(time.RFC3339Nano, headers["dlq.occurred_at"]); err != nil {
			t.Fatalf("unexpected DLQ timestamp: %v", err)
		}
		return nil
	})
	if err := handler.Handle(t.Context(), bad); err != nil {
		t.Fatal(err)
	}
	gomock.InOrder(
		usecase.EXPECT().Execute(gomock.Any(), id, params).Return(true, nil),
		usecase.EXPECT().Execute(gomock.Any(), id, params).Return(false, nil),
	)
	valid := &kgo.Record{Topic: bad.Topic, Value: []byte(message)}
	for range 2 {
		if err := handler.Handle(t.Context(), valid); err != nil {
			t.Fatal(err)
		}
	}
	failure := errors.New("DLQ unavailable")
	writer.EXPECT().Write(gomock.Any(), gomock.Any()).Return(failure)
	if err := handler.Handle(t.Context(), bad); !errors.Is(err, failure) {
		t.Fatalf("DLQ error = %v, want %v", err, failure)
	}
}
