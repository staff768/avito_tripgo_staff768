package tripcommands

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/trace"
)

type Handler struct {
	usecase  usecase
	writer   dlqWriter
	dlqTopic string
	logger   *slog.Logger
	tracer   trace.Tracer
	consumed metric.Int64Counter
}

func New(uc usecase, writer dlqWriter, dlqTopic string, logger *slog.Logger, tp trace.TracerProvider, mp metric.MeterProvider) (*Handler, error) {
	consumed, err := mp.Meter("tripgo/kafka").Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, fmt.Errorf("create commands counter: %w", err)
	}
	return &Handler{
		usecase: uc, writer: writer, dlqTopic: dlqTopic, logger: logger,
		tracer: tp.Tracer("tripgo/kafka"), consumed: consumed,
	}, nil
}

func (h *Handler) Handle(ctx context.Context, record *kgo.Record) error {
	ctx, span := h.tracer.Start(ctx, "consume", trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(attribute.String("messaging.destination.name", record.Topic)))
	defer span.End()
	id, params, reason, err := decodeCommand(record.Value)
	result := "ok"
	if err == nil {
		var created bool
		created, err = h.usecase.Execute(ctx, id, params)
		reason = "processing_failed"
		if !created {
			result = "duplicate"
		}
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, reason)
		if writeErr := h.deadLetter(ctx, record, reason, err); writeErr != nil {
			return writeErr
		}
		result = "dlq"
	}
	h.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
	return nil
}

func (h *Handler) deadLetter(ctx context.Context, source *kgo.Record, reason string, cause error) error {
	headers := append([]kgo.RecordHeader(nil), source.Headers...)
	headers = append(headers,
		kgo.RecordHeader{Key: "dlq.reason", Value: []byte(reason)},
		kgo.RecordHeader{Key: "dlq.error", Value: []byte(cause.Error())},
		kgo.RecordHeader{Key: "dlq.original_topic", Value: []byte(source.Topic)},
		kgo.RecordHeader{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(int(source.Partition)))},
		kgo.RecordHeader{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(source.Offset, 10))},
		kgo.RecordHeader{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339Nano))},
	)
	if err := h.writer.Write(ctx, &kgo.Record{Topic: h.dlqTopic, Key: source.Key, Value: source.Value, Headers: headers}); err != nil {
		return fmt.Errorf("send command to DLQ: %w", err)
	}
	h.logger.ErrorContext(ctx, "command sent to DLQ", "topic", source.Topic, "partition", source.Partition, "offset", source.Offset, "reason", reason)
	return nil
}
