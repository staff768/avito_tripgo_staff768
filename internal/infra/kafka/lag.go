package kafka

import (
	"context"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/metric"
)

func RegisterLag(mp metric.MeterProvider, broker *kgo.Client, group, topic string, timeout time.Duration) error {
	meter := mp.Meter("tripgo/kafka")
	gauge, err := meter.Int64ObservableGauge("tripgo.consumer.lag")
	if err != nil {
		return fmt.Errorf("create consumer lag gauge: %w", err)
	}
	admin := kadm.NewClient(broker)
	_, err = meter.RegisterCallback(func(ctx context.Context, observer metric.Observer) error {
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		groups, err := admin.Lag(ctx, group)
		if lag, ok := groups[group]; err == nil && ok && lag.Error() == nil {
			observer.ObserveInt64(gauge, lag.Lag.TotalByTopic()[topic].Lag)
		}
		return nil
	}, gauge)
	return err
}
