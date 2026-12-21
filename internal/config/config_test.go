package config

import (
	"testing"

	"github.com/caarlos0/env/v11"
)

func TestResilienceSettings(t *testing.T) {
	keys := []string{
		"PUSH_RETRY_MAX_ATTEMPTS", "PUSH_BACKOFF_INITIAL", "PUSH_BACKOFF_MAX",
		"PUSH_BACKOFF_MULTIPLIER", "PUSH_BACKOFF_JITTER", "PUSH_RATE_LIMIT_RPS", "PUSH_RATE_LIMIT_BURST",
		"PUSH_BREAKER_FAILURES", "PUSH_BREAKER_SUCCESSES", "PUSH_BREAKER_OPEN_TIMEOUT",
		"CACHE_TTL", "CACHE_SHARDS", "CACHE_MAX_ENTRIES",
	}
	for _, key := range keys {
		t.Run(key, func(t *testing.T) {
			vars := map[string]string{
				"DATABASE_URL":                "postgres://localhost/tripgo",
				"OTEL_EXPORTER_OTLP_ENDPOINT": "http://localhost",
				"PUSH_GRPC_ADDR":              "localhost:9090",
				"BROKER_BROKERS":              "localhost:9092",
			}
			var cfg Config
			if err := env.ParseWithOptions(&cfg, env.Options{Environment: vars}); err != nil {
				t.Fatal(err)
			}
			if err := cfg.Validate(); err != nil {
				t.Fatal(err)
			}
			vars[key] = "0"
			if err := env.ParseWithOptions(&cfg, env.Options{Environment: vars}); err != nil {
				t.Fatal(err)
			}
			if err := cfg.Validate(); err == nil {
				t.Fatalf("%s=0 was accepted", key)
			}
		})
	}
}
