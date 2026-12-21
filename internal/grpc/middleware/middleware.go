package middleware

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/staff768/avito_tripgo_staff768/internal/grpc/domainerror"
)

type stack struct {
	logger     *slog.Logger
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
	duration   metric.Float64Histogram
}

func New(logger *slog.Logger, tp trace.TracerProvider, mp metric.MeterProvider, propagator propagation.TextMapPropagator) ([]grpc.ServerOption, error) {
	duration, err := mp.Meter("tripgo/grpc").Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, fmt.Errorf("create grpc server histogram: %w", err)
	}
	s := stack{logger: logger, tracer: tp.Tracer("tripgo/grpc"), propagator: propagator, duration: duration}
	return []grpc.ServerOption{
		grpc.ChainUnaryInterceptor(s.trace, s.observe, s.recover),
		grpc.ChainStreamInterceptor(s.stream),
	}, nil
}

func (s stack) trace(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	ctx, span := s.startSpan(ctx, info.FullMethod)
	defer span.End()
	resp, err := next(ctx, req)
	setSpanStatus(span, err)
	return resp, err
}

func (s stack) startSpan(ctx context.Context, method string) (context.Context, trace.Span) {
	md, _ := metadata.FromIncomingContext(ctx)
	carrier := propagation.MapCarrier{}
	for name, values := range md {
		if len(values) > 0 {
			carrier[name] = values[0]
		}
	}
	ctx = s.propagator.Extract(ctx, carrier)
	return s.tracer.Start(ctx, method, trace.WithSpanKind(trace.SpanKindServer),
		trace.WithAttributes(attribute.String("rpc.method", method)))
}

func setSpanStatus(span trace.Span, err error) {
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(status.Code(err))))
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, status.Code(err).String())
	}
}

func (s stack) observe(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
	startedAt := time.Now()
	resp, err := next(ctx, req)
	mapped := domainerror.Status(err)
	if _, healthCall := info.Server.(healthv1.HealthServer); healthCall {
		if _, hasStatus := status.FromError(err); hasStatus {
			mapped = err
		}
	}
	s.record(ctx, info.FullMethod, startedAt, mapped, err)
	return resp, mapped
}

func (s stack) record(ctx context.Context, method string, startedAt time.Time, result, cause error) {
	code := status.Code(result)
	duration := time.Since(startedAt)
	s.duration.Record(ctx, duration.Seconds(), metric.WithAttributes(attribute.String("rpc.method", method),
		attribute.Int("rpc.grpc.status_code", int(code))))
	fields := []any{"method", method, "status", code.String(), "duration_ms", duration.Milliseconds()}
	if code == grpccodes.Internal {
		s.logger.ErrorContext(ctx, "grpc request handled", append(fields, "error", cause)...)
	} else {
		s.logger.InfoContext(ctx, "grpc request handled", fields...)
	}
}

func (s stack) recover(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (resp any, err error) {
	defer func() {
		if value := recover(); value != nil {
			err = fmt.Errorf("grpc panic: %v\n%s", value, debug.Stack())
		}
	}()
	return next(ctx, req)
}

type tracedStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s tracedStream) Context() context.Context { return s.ctx }

func (s stack) stream(service any, stream grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
	ctx, span := s.startSpan(stream.Context(), info.FullMethod)
	defer span.End()
	startedAt := time.Now()
	defer func() {
		cause := err
		if value := recover(); value != nil {
			cause = fmt.Errorf("grpc panic: %v\n%s", value, debug.Stack())
			err = domainerror.Status(cause)
		}
		setSpanStatus(span, err)
		s.record(ctx, info.FullMethod, startedAt, err, cause)
	}()
	return next(service, tracedStream{ServerStream: stream, ctx: ctx})
}
