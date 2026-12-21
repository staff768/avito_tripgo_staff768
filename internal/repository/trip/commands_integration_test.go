//go:build integration

package trip_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/joho/godotenv"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric/noop"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	"github.com/staff768/avito_tripgo_staff768/internal/consumer/tripcommands"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/clock"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/kafka"
	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
	repository "github.com/staff768/avito_tripgo_staff768/internal/repository/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/create"
)

type tripObserver struct{}

func (tripObserver) Created(context.Context) {}

func TestKafkaCommands(t *testing.T) {
	spans := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(spans))
	t.Cleanup(func() {
		if err := tp.Shutdown(context.WithoutCancel(t.Context())); err != nil {
			t.Error(err)
		}
	})
	f := setupWithTracer(t, tp)
	brokers := testBrokers(t)
	producer, err := kafka.NewProducer(brokers, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(producer.Close)
	admin := kadm.NewClient(producer)
	topic := "tripgo-test-" + uuid.NewString()
	dlq, group := topic+".dlq", topic+"-consumer"
	topics, err := admin.CreateTopics(f.ctx, 1, 1, nil, topic, dlq)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := admin.DeleteTopics(ctx, topic, dlq); err != nil {
			t.Error(err)
		}
	})
	if err := topics.Error(); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	mp := noop.NewMeterProvider()
	retries, err := retry.New(config.Retry{MaxAttempts: 3, Initial: time.Millisecond, Max: time.Second, Multiplier: 2, Jitter: 0.2}, logger, mp)
	if err != nil {
		t.Fatal(err)
	}
	publisher, err := kafka.NewPublisher(producer, retries, topic+".events", 3*time.Second, logger, tp, mp)
	if err != nil {
		t.Fatal(err)
	}
	creates := create.New(f.tx, tripCache(t, f), f.trips, f.history, clock.Clock{}, tripObserver{}, logger)
	commands := create.NewCommandUsecase(creates, repository.NewInbox(f.tx, 3*time.Second))
	handler, err := tripcommands.New(commands, publisher, dlq, logger, tp, mp)
	if err != nil {
		t.Fatal(err)
	}
	consumer, err := kafka.NewConsumer(brokers, group, topic, 3*time.Second, handler, logger)
	if err != nil {
		t.Fatal(err)
	}
	consumer.Start(f.ctx)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := consumer.Shutdown(ctx); err != nil {
			t.Error(err)
		}
		if result, err := admin.DeleteGroup(ctx, group); err != nil || result.Err != nil {
			t.Errorf("delete group: %v %v", err, result.Err)
		}
	})

	first, conflict, next := uuid.New(), uuid.New(), uuid.New()
	driver := uuid.New()
	messages := [][]byte{
		commandBody(first, driver), commandBody(first, driver), commandBody(conflict, driver),
		[]byte("{"), commandBody(next, uuid.New()),
	}
	sent := make([]*kgo.Record, 0, len(messages))
	for i, value := range messages {
		key := fmt.Appendf(nil, "test-%d", i)
		record := &kgo.Record{
			Topic: topic, Key: key, Value: value,
			Headers: []kgo.RecordHeader{{Key: "content-type", Value: []byte("application/json")}},
		}
		if err := publisher.Write(f.ctx, record); err != nil {
			t.Fatal(err)
		}
		sent = append(sent, record)
	}
	waitForOffset(t, f.ctx, admin, group, topic, int64(len(messages)))
	checkInbox(t, f, first, next)
	checkDLQ(t, f.ctx, brokers, topic, dlq, sent[2:4])
	checkCommandTrace(t, spans.Ended(), topic)
}

func checkCommandTrace(t *testing.T, spans []sdktrace.ReadOnlySpan, topic string) {
	t.Helper()
	published := make(map[trace.SpanID]trace.TraceID)
	consumed := make(map[trace.SpanID]trace.TraceID)
	for _, span := range spans {
		if span.Name() == "publish" && span.SpanKind() == trace.SpanKindProducer &&
			spanAttribute(span, "messaging.destination.name") == topic {
			published[span.SpanContext().SpanID()] = span.SpanContext().TraceID()
		}
	}
	for _, span := range spans {
		if span.Name() == "consume" && span.SpanKind() == trace.SpanKindConsumer && span.Parent().IsRemote() &&
			published[span.Parent().SpanID()] == span.SpanContext().TraceID() {
			consumed[span.SpanContext().SpanID()] = span.SpanContext().TraceID()
		}
	}
	inserted := 0
	for _, span := range spans {
		if consumed[span.Parent().SpanID()] == span.SpanContext().TraceID() &&
			spanAttribute(span, "db.operation.name") == "INSERT" && spanAttribute(span, "db.collection.name") == "trips" &&
			spanAttribute(span, "error.type") == "" {
			inserted++
		}
	}
	if len(published) != 5 || len(consumed) != 5 || inserted != 2 {
		t.Fatalf("trace chain: %d publish, %d consume, %d trip inserts", len(published), len(consumed), inserted)
	}
}

func spanAttribute(span sdktrace.ReadOnlySpan, key string) string {
	for _, attr := range span.Attributes() {
		if string(attr.Key) == key {
			return attr.Value.AsString()
		}
	}
	return ""
}

func testBrokers(t *testing.T) []string {
	t.Helper()
	raw := os.Getenv("BROKER_BROKERS")
	if raw == "" {
		env, err := godotenv.Read("../../../.env")
		if err != nil {
			t.Fatal("read integration environment")
		}
		raw = env["BROKER_BROKERS"]
	}
	if raw == "" {
		t.Fatal("BROKER_BROKERS is required for integration tests")
	}
	return strings.Split(raw, ",")
}

func commandBody(id, driver uuid.UUID) []byte {
	return fmt.Appendf(nil, `{"command_id":%q,"user_id":%q,"driver_id":%q,"price":250,"start_point":{"latitude":59,"longitude":30},"end_point":{"latitude":60,"longitude":31},"issued_at":"2026-09-25T13:00:00Z"}`, id, uuid.New(), driver)
}

func waitForOffset(t *testing.T, ctx context.Context, admin *kadm.Client, group, topic string, want int64) {
	t.Helper()
	ticks := time.NewTicker(100 * time.Millisecond)
	defer ticks.Stop()
	for {
		offsets, err := admin.FetchOffsets(ctx, group)
		if entry, ok := offsets.Lookup(topic, 0); err == nil && ok && entry.At == want {
			return
		}
		select {
		case <-ctx.Done():
			t.Fatalf("group %s did not commit offset %d: %v", group, want, err)
		case <-ticks.C:
		}
	}
}

func checkInbox(t *testing.T, f fixture, first, next uuid.UUID) {
	t.Helper()
	var trips, commands, linked int
	err := f.pool.QueryRow(f.ctx, `SELECT (SELECT count(*) FROM trips),
		(SELECT count(*) FROM processed_commands),
		(SELECT count(*) FROM processed_commands JOIN trips ON trip_id = trips.id WHERE command_id IN ($1, $2))`,
		first, next).Scan(&trips, &commands, &linked)
	if err != nil || trips != 2 || commands != 2 || linked != 2 {
		t.Fatalf("trips=%d commands=%d linked=%d err=%v", trips, commands, linked, err)
	}
}

func checkDLQ(t *testing.T, ctx context.Context, brokers []string, source, dlq string, messages []*kgo.Record) {
	t.Helper()
	reader, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumeTopics(dlq))
	if err != nil {
		t.Fatal(err)
	}
	defer reader.Close()
	reasons := []string{"processing_failed", "invalid_json"}
	for i, message := range messages {
		fetches := reader.PollRecords(ctx, 1)
		if len(fetches.Records()) != 1 {
			t.Fatalf("DLQ fetch errors: %v", fetches.Errors())
		}
		record := fetches.Records()[0]
		headers := make(map[string]string)
		for _, header := range record.Headers {
			headers[header.Key] = string(header.Value)
		}
		if string(record.Value) != string(message.Value) || string(record.Key) != string(message.Key) ||
			headers["dlq.original_topic"] != source || headers["dlq.original_partition"] != "0" ||
			headers["dlq.original_offset"] != fmt.Sprint(i+2) || headers["dlq.reason"] != reasons[i] ||
			headers["dlq.error"] == "" || headers["dlq.occurred_at"] == "" {
			t.Fatalf("unexpected DLQ record: %q, %v", record.Value, headers)
		}
		var traceParents []string
		for _, header := range record.Headers {
			if header.Key == "traceparent" {
				traceParents = append(traceParents, string(header.Value))
			}
		}
		prefix := record.Headers[:min(len(record.Headers), len(message.Headers))]
		if !slices.EqualFunc(prefix, message.Headers, func(actual, original kgo.RecordHeader) bool {
			return actual.Key == original.Key && bytes.Equal(actual.Value, original.Value)
		}) || len(traceParents) != 2 || traceParents[0] == traceParents[1] {
			t.Fatalf("DLQ did not preserve the source trace header and append its own: %v", traceParents)
		}
	}
}
