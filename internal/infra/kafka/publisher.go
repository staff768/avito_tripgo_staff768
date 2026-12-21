//go:generate go tool mockgen -source publisher.go -destination publisher_mocks_test.go -package kafka
package kafka

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kerr"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/staff768/avito_tripgo_staff768/internal/infra/retry"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

const completedType = "trip.completed"

type producer interface {
	Produce(context.Context, *kgo.Record, func(*kgo.Record, error))
}

type Publisher struct {
	retries   *retry.Policy
	client    producer
	topic     string
	timeout   time.Duration
	logger    *slog.Logger
	tracer    trace.Tracer
	duration  metric.Float64Histogram
	published metric.Int64Counter
}

func NewProducer(brokers []string, timeout time.Duration) (*kgo.Client, error) {
	return kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.RecordDeliveryTimeout(max(time.Second, timeout)),
		kgo.RecordRetries(0),
		kgo.DisableIdempotentWrite(),
	)
}

func NewPublisher(client producer, retries *retry.Policy, topic string, timeout time.Duration, logger *slog.Logger, tp trace.TracerProvider, mp metric.MeterProvider) (*Publisher, error) {
	meter := mp.Meter("tripgo/kafka")
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create publish histogram: %w", err)
	}
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, fmt.Errorf("create event counter: %w", err)
	}
	return &Publisher{
		client: client, retries: retries, topic: topic, timeout: timeout, logger: logger,
		tracer: tp.Tracer("tripgo/kafka"), duration: duration, published: published,
	}, nil
}

func (p *Publisher) TripCompleted(ctx context.Context, trip model.Trip) {
	record, err := completedRecord(p.topic, trip)
	if err == nil {
		err = p.Write(ctx, record)
	}
	result := "ok"
	if err != nil {
		result = "error"
		p.logger.ErrorContext(ctx, "publish trip completed failed", "trip_id", trip.ID, "error", err)
	}
	p.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", completedType), attribute.String("result", result)))
}

func (p *Publisher) Write(ctx context.Context, record *kgo.Record) error {
	destination := attribute.String("messaging.destination.name", record.Topic)
	ctx, span := p.tracer.Start(ctx, "publish", trace.WithSpanKind(trace.SpanKindProducer), trace.WithAttributes(destination))
	defer span.End()
	(propagation.TraceContext{}).Inject(ctx, recordHeaders{record: record})
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	start := time.Now()
	err := p.retries.Do(ctx, "kafka.publish", func(attempt context.Context) error {
		copyRecord := *record
		result := make(chan error, 1)
		p.client.Produce(attempt, &copyRecord, func(_ *kgo.Record, err error) { result <- err })
		select {
		case <-attempt.Done():
			return attempt.Err()
		case err := <-result:
			return err
		}
	}, classify)
	p.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(destination))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return fmt.Errorf("publish to %s: %w", record.Topic, err)
	}
	return nil
}

func completedRecord(topic string, trip model.Trip) (*kgo.Record, error) {
	eventID := uuid.NewString()
	body, err := json.Marshal(struct {
		EventID    string    `json:"event_id"`
		EventType  string    `json:"event_type"`
		TripID     uuid.UUID `json:"trip_id"`
		UserID     uuid.UUID `json:"user_id"`
		DriverID   uuid.UUID `json:"driver_id"`
		Price      int64     `json:"price"`
		StartedAt  time.Time `json:"started_at"`
		FinishedAt time.Time `json:"finished_at"`
		OccurredAt time.Time `json:"occurred_at"`
	}{
		EventID: eventID, EventType: completedType, TripID: trip.ID, UserID: trip.UserID, DriverID: trip.DriverID,
		Price: trip.Price, StartedAt: trip.StartedAt.UTC(), FinishedAt: trip.FinishedAt.UTC(), OccurredAt: time.Now().UTC(),
	})
	if err != nil {
		return nil, fmt.Errorf("encode trip completed: %w", err)
	}
	return &kgo.Record{Topic: topic, Key: []byte(trip.ID.String()), Value: body, Headers: []kgo.RecordHeader{
		{Key: "event_type", Value: []byte(completedType)},
		{Key: "event_id", Value: []byte(eventID)},
		{Key: "content-type", Value: []byte("application/json")},
	}}, nil
}

func classify(err error) (time.Duration, bool) {
	return retry.Backoff, kerr.IsRetriable(err) || kgo.IsRetryableBrokerErr(err) ||
		errors.Is(err, context.DeadlineExceeded) || errors.Is(err, kgo.ErrRecordTimeout) ||
		errors.Is(err, kgo.ErrRecordRetries)
}
