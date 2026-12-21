package config

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"
	"github.com/joho/godotenv"
)

type Retry struct {
	MaxAttempts int           `env:"PUSH_RETRY_MAX_ATTEMPTS" envDefault:"3"`
	Initial     time.Duration `env:"PUSH_BACKOFF_INITIAL" envDefault:"100ms"`
	Max         time.Duration `env:"PUSH_BACKOFF_MAX" envDefault:"2s"`
	Multiplier  float64       `env:"PUSH_BACKOFF_MULTIPLIER" envDefault:"2.0"`
	Jitter      float64       `env:"PUSH_BACKOFF_JITTER" envDefault:"0.2"`
}

type Breaker struct {
	Failures    int           `env:"PUSH_BREAKER_FAILURES" envDefault:"5"`
	OpenTimeout time.Duration `env:"PUSH_BREAKER_OPEN_TIMEOUT" envDefault:"10s"`
	Successes   int           `env:"PUSH_BREAKER_SUCCESSES" envDefault:"2"`
}

type Cache struct {
	TTL        time.Duration `env:"CACHE_TTL" envDefault:"30s"`
	MaxEntries int           `env:"CACHE_MAX_ENTRIES" envDefault:"10000"`
	Shards     int           `env:"CACHE_SHARDS" envDefault:"16"`
}

type Config struct {
	Retry              Retry
	Breaker            Breaker
	Cache              Cache
	PushRateLimitRPS   int `env:"PUSH_RATE_LIMIT_RPS" envDefault:"20"`
	PushRateLimitBurst int `env:"PUSH_RATE_LIMIT_BURST" envDefault:"40"`

	OTelServiceName    string        `env:"OTEL_SERVICE_NAME" envDefault:"trip-service"`
	ServiceVersion     string        `env:"SERVICE_VERSION" envDefault:"local"`
	OTelEndpoint       string        `env:"OTEL_EXPORTER_OTLP_ENDPOINT,required"`
	OTelProtocol       string        `env:"OTEL_EXPORTER_OTLP_PROTOCOL" envDefault:"http/protobuf"`
	OTelSampler        string        `env:"OTEL_TRACES_SAMPLER" envDefault:"parentbased_always_on"`
	OTelSamplerArg     float64       `env:"OTEL_TRACES_SAMPLER_ARG" envDefault:"1"`
	OTelMetricInterval time.Duration `env:"OTEL_METRIC_EXPORT_INTERVAL_DURATION" envDefault:"5s"`

	HTTPAddr        string        `env:"HTTP_ADDR" envDefault:":8080"`
	GRPCAddr        string        `env:"GRPC_ADDR" envDefault:":9091"`
	ShutdownTimeout time.Duration `env:"SHUTDOWN_TIMEOUT" envDefault:"10s"`

	HTTPReadTimeout       time.Duration `env:"HTTP_READ_TIMEOUT" envDefault:"5s"`
	HTTPReadHeaderTimeout time.Duration `env:"HTTP_READ_HEADER_TIMEOUT" envDefault:"3s"`
	HTTPWriteTimeout      time.Duration `env:"HTTP_WRITE_TIMEOUT" envDefault:"10s"`
	HTTPIdleTimeout       time.Duration `env:"HTTP_IDLE_TIMEOUT" envDefault:"60s"`

	LogLevel string `env:"LOG_LEVEL" envDefault:"info"`

	DatabaseURL             string        `env:"DATABASE_URL,required"`
	DatabaseMaxConns        int32         `env:"DATABASE_MAX_CONNS" envDefault:"10"`
	DatabaseMinConns        int32         `env:"DATABASE_MIN_CONNS" envDefault:"2"`
	DatabaseMaxConnLifetime time.Duration `env:"DATABASE_MAX_CONN_LIFETIME" envDefault:"30m"`
	DatabaseConnectTimeout  time.Duration `env:"DATABASE_CONNECT_TIMEOUT" envDefault:"5s"`
	DatabaseQueryTimeout    time.Duration `env:"DATABASE_QUERY_TIMEOUT" envDefault:"3s"`

	PositionCheckInterval time.Duration `env:"POSITION_CHECK_INTERVAL" envDefault:"30s"`
	PositionStaleAfter    time.Duration `env:"POSITION_STALE_AFTER" envDefault:"60s"`
	PositionWorkers       int           `env:"POSITION_WORKERS" envDefault:"4"`
	PositionQueueSize     int           `env:"POSITION_QUEUE_SIZE" envDefault:"100"`
	PositionScanBatchSize int           `env:"POSITION_SCAN_BATCH_SIZE" envDefault:"100"`
	PushGRPCAddr          string        `env:"PUSH_GRPC_ADDR,required"`
	PushRequestTimeout    time.Duration `env:"PUSH_REQUEST_TIMEOUT" envDefault:"1s"`

	BrokerBrokers        []string      `env:"BROKER_BROKERS,required"`
	BrokerRequestTimeout time.Duration `env:"BROKER_REQUEST_TIMEOUT" envDefault:"3s"`
	TripEventsTopic      string        `env:"TRIP_EVENTS_TOPIC" envDefault:"trip.events.v1"`
	TripCommandsTopic    string        `env:"TRIP_COMMANDS_TOPIC" envDefault:"trip.commands.v1"`
	TripCommandsDLQTopic string        `env:"TRIP_COMMANDS_DLQ_TOPIC" envDefault:"trip.commands.v1.dlq"`
	ConsumerGroup        string        `env:"CONSUMER_GROUP" envDefault:"trip-service"`
}

func Load() (*Config, error) {
	if err := godotenv.Load(); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("load .env: %w", err)
	}

	cfg := &Config{}
	if err := env.Parse(cfg); err != nil {
		return nil, fmt.Errorf("parse env: %w", err)
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (c *Config) Validate() error {
	for name, value := range map[string]time.Duration{
		"HTTP_READ_TIMEOUT": c.HTTPReadTimeout, "HTTP_READ_HEADER_TIMEOUT": c.HTTPReadHeaderTimeout,
		"HTTP_WRITE_TIMEOUT": c.HTTPWriteTimeout, "HTTP_IDLE_TIMEOUT": c.HTTPIdleTimeout,
		"SHUTDOWN_TIMEOUT": c.ShutdownTimeout, "DATABASE_MAX_CONN_LIFETIME": c.DatabaseMaxConnLifetime,
		"DATABASE_CONNECT_TIMEOUT": c.DatabaseConnectTimeout, "DATABASE_QUERY_TIMEOUT": c.DatabaseQueryTimeout,
		"OTEL_METRIC_EXPORT_INTERVAL_DURATION": c.OTelMetricInterval,
		"POSITION_CHECK_INTERVAL":              c.PositionCheckInterval, "POSITION_STALE_AFTER": c.PositionStaleAfter,
		"PUSH_REQUEST_TIMEOUT":   c.PushRequestTimeout,
		"BROKER_REQUEST_TIMEOUT": c.BrokerRequestTimeout,
	} {
		if value <= 0 {
			return fmt.Errorf("%s must be positive", name)
		}
	}
	if c.HTTPAddr == "" || c.DatabaseURL == "" || c.OTelServiceName == "" {
		return errors.New("HTTP_ADDR, DATABASE_URL and OTEL_SERVICE_NAME must not be empty")
	}
	if c.DatabaseMaxConns <= 0 || c.DatabaseMinConns < 0 || c.DatabaseMinConns > c.DatabaseMaxConns {
		return errors.New("invalid database pool limits")
	}
	if c.PositionWorkers <= 0 || c.PositionQueueSize <= 0 {
		return errors.New("POSITION_WORKERS and POSITION_QUEUE_SIZE must be positive")
	}
	if c.PositionScanBatchSize <= 0 {
		return errors.New("POSITION_SCAN_BATCH_SIZE must be positive")
	}
	if err := c.validateResilience(); err != nil {
		return err
	}
	if err := c.validateMessaging(); err != nil {
		return err
	}
	var level slog.Level
	if err := level.UnmarshalText([]byte(c.LogLevel)); err != nil {
		return fmt.Errorf("LOG_LEVEL: %w", err)
	}
	if c.OTelProtocol != "grpc" && c.OTelProtocol != "http/protobuf" {
		return errors.New("OTEL_EXPORTER_OTLP_PROTOCOL must be grpc or http/protobuf")
	}
	endpoint, err := url.Parse(c.OTelEndpoint)
	if err != nil || endpoint.Host == "" || (endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return errors.New("OTEL_EXPORTER_OTLP_ENDPOINT must be an HTTP(S) URL")
	}
	switch c.OTelSampler {
	case "always_on", "always_off", "traceidratio", "parentbased_always_on", "parentbased_always_off", "parentbased_traceidratio":
	default:
		return errors.New("unsupported OTEL_TRACES_SAMPLER")
	}
	if c.OTelSamplerArg < 0 || c.OTelSamplerArg > 1 {
		return errors.New("OTEL_TRACES_SAMPLER_ARG must be between 0 and 1")
	}
	return nil
}

func (c *Config) validateMessaging() error {
	for name, value := range map[string]string{
		"GRPC_ADDR": c.GRPCAddr, "PUSH_GRPC_ADDR": c.PushGRPCAddr,
		"TRIP_EVENTS_TOPIC": c.TripEventsTopic, "TRIP_COMMANDS_TOPIC": c.TripCommandsTopic,
		"TRIP_COMMANDS_DLQ_TOPIC": c.TripCommandsDLQTopic, "CONSUMER_GROUP": c.ConsumerGroup,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%s must not be empty", name)
		}
	}
	if len(c.BrokerBrokers) == 0 {
		return errors.New("BROKER_BROKERS must not be empty")
	}
	for i, broker := range c.BrokerBrokers {
		c.BrokerBrokers[i] = strings.TrimSpace(broker)
		if c.BrokerBrokers[i] == "" {
			return errors.New("BROKER_BROKERS must contain non-empty addresses")
		}
	}
	if c.TripEventsTopic == c.TripCommandsTopic || c.TripEventsTopic == c.TripCommandsDLQTopic || c.TripCommandsTopic == c.TripCommandsDLQTopic {
		return errors.New("event, command and DLQ topics must be distinct")
	}
	return nil
}

func (c *Config) validateResilience() error {
	for name, value := range map[string]int{
		"PUSH_RETRY_MAX_ATTEMPTS": c.Retry.MaxAttempts, "PUSH_RATE_LIMIT_RPS": c.PushRateLimitRPS,
		"PUSH_RATE_LIMIT_BURST": c.PushRateLimitBurst, "PUSH_BREAKER_FAILURES": c.Breaker.Failures,
		"PUSH_BREAKER_SUCCESSES": c.Breaker.Successes, "CACHE_SHARDS": c.Cache.Shards,
	} {
		if value <= 0 {
			return fmt.Errorf("%s must be positive", name)
		}
	}
	switch {
	case c.Retry.Initial <= 0 || c.Retry.Max < c.Retry.Initial:
		return errors.New("expected 0 < PUSH_BACKOFF_INITIAL <= PUSH_BACKOFF_MAX")
	case !(c.Retry.Multiplier > 1 && c.Retry.Multiplier <= math.MaxFloat64):
		return errors.New("PUSH_BACKOFF_MULTIPLIER must be finite and greater than 1")
	case !(c.Retry.Jitter > 0 && c.Retry.Jitter <= 1):
		return errors.New("PUSH_BACKOFF_JITTER must be in (0, 1]")
	case c.Breaker.OpenTimeout <= 0:
		return errors.New("PUSH_BREAKER_OPEN_TIMEOUT must be positive")
	case c.Cache.MaxEntries < c.Cache.Shards:
		return errors.New("CACHE_MAX_ENTRIES must be at least CACHE_SHARDS")
	case c.Cache.TTL <= 0:
		return errors.New("CACHE_TTL must be positive")
	}
	return nil
}
