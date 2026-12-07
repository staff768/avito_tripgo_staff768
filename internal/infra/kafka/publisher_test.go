package kafka

import (
	"context"
	"encoding/json"
	"errors"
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

func TestCompletedRecord(t *testing.T) {
	finished := time.Now().UTC()
	trip := model.Trip{
		ID: uuid.New(), UserID: uuid.New(), DriverID: uuid.New(), Price: 250,
		StartedAt: finished.Add(-time.Hour), FinishedAt: &finished,
	}
	record, err := completedRecord("trip.events.v1", trip)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(record.Value, &body); err != nil {
		t.Fatal(err)
	}
	headers := make(map[string]string)
	for _, header := range record.Headers {
		headers[header.Key] = string(header.Value)
	}
	if record.Topic != "trip.events.v1" || string(record.Key) != trip.ID.String() ||
		headers["event_type"] != "trip.completed" || headers["content-type"] != "application/json" {
		t.Fatalf("unexpected record: %+v", record)
	}
	if id, err := uuid.Parse(headers["event_id"]); err != nil || body["event_id"] != id.String() {
		t.Fatalf("event UUID differs between header and payload: %v", body)
	}
	if body["event_type"] != "trip.completed" || body["trip_id"] != trip.ID.String() ||
		body["user_id"] != trip.UserID.String() || body["driver_id"] != trip.DriverID.String() || body["price"] != float64(trip.Price) ||
		body["started_at"] != trip.StartedAt.Format(time.RFC3339Nano) || body["finished_at"] != finished.Format(time.RFC3339Nano) {
		t.Fatalf("unexpected payload: %v", body)
	}
	occurredAt, _ := body["occurred_at"].(string)
	if _, err := time.Parse(time.RFC3339Nano, occurredAt); err != nil {
		t.Fatalf("unexpected occurred_at: %q", occurredAt)
	}
}

func TestWriteUsesDeadlineAndReturnsBrokerError(t *testing.T) {
	client := NewMockproducer(gomock.NewController(t))
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	publisher, err := NewPublisher(client, "trip.events.v1", time.Second, logger, tracenoop.NewTracerProvider(), noop.NewMeterProvider())
	if err != nil {
		t.Fatal(err)
	}
	record := &kgo.Record{Topic: "trip.events.v1"}
	failure := errors.New("broker unavailable")
	client.EXPECT().ProduceSync(gomock.Any(), record).DoAndReturn(
		func(ctx context.Context, records ...*kgo.Record) kgo.ProduceResults {
			if _, ok := ctx.Deadline(); !ok {
				t.Fatal("producer received no deadline")
			}
			return kgo.ProduceResults{{Record: records[0], Err: failure}}
		},
	)
	if err := publisher.Write(t.Context(), record); !errors.Is(err, failure) {
		t.Fatalf("write error = %v, want %v", err, failure)
	}
}
