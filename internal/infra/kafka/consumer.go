package kafka

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
)

const maxPollRecords = 8

type commandHandler interface {
	Handle(context.Context, *kgo.Record) error
}

type Consumer struct {
	client  *kgo.Client
	handler commandHandler
	logger  *slog.Logger
	timeout time.Duration

	stopPoll context.CancelFunc
	stopWork context.CancelFunc
	done     chan struct{}
}

func NewConsumer(brokers []string, group, topic string, timeout time.Duration, handler commandHandler, logger *slog.Logger) (*Consumer, error) {
	client, err := kgo.NewClient(kgo.SeedBrokers(brokers...), kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic),
		kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll())
	if err != nil {
		return nil, fmt.Errorf("create Kafka consumer: %w", err)
	}
	return &Consumer{client: client, handler: handler, logger: logger, timeout: timeout, done: make(chan struct{})}, nil
}

func (c *Consumer) Start(ctx context.Context) {
	poll, stopPoll := context.WithCancel(ctx)
	work, stopWork := context.WithCancel(context.WithoutCancel(ctx))
	c.stopPoll, c.stopWork = stopPoll, stopWork
	c.logger.InfoContext(ctx, "command consumer started")
	go func() {
		defer close(c.done)
		defer stopWork()
		defer stopPoll()
		defer c.logger.InfoContext(work, "command consumer stopped")
		defer c.client.CloseAllowingRebalance()
		for poll.Err() == nil {
			fetches := c.client.PollRecords(poll, maxPollRecords)
			if poll.Err() == nil {
				for _, failure := range fetches.Errors() {
					c.logger.WarnContext(poll, "fetch commands failed", "topic", failure.Topic, "partition", failure.Partition, "error", failure.Err)
				}
			}
			c.processBatch(poll, work, fetches)
		}
	}()
}

func (c *Consumer) Shutdown(ctx context.Context) error {
	c.stopPoll()
	select {
	case <-c.done:
		return nil
	case <-ctx.Done():
		c.stopWork()
		return fmt.Errorf("drain command consumer: %w", ctx.Err())
	}
}

type partitionResult struct {
	committable *kgo.Record
	failed      *kgo.Record
}

func (c *Consumer) processBatch(poll, work context.Context, fetches kgo.Fetches) {
	defer c.client.AllowRebalance()
	partitions := make(map[int32][]*kgo.Record)
	fetches.EachRecord(func(record *kgo.Record) {
		partitions[record.Partition] = append(partitions[record.Partition], record)
	})
	results := make(chan partitionResult, len(partitions))
	var pending sync.WaitGroup
	for _, records := range partitions {
		pending.Go(func() { results <- c.processPartition(poll, work, records) })
	}
	pending.Wait()
	close(results)
	committable := make([]*kgo.Record, 0, len(partitions))
	rewind := make([]*kgo.Record, 0, len(partitions))
	for result := range results {
		if result.committable != nil {
			committable = append(committable, result.committable)
		}
		if result.failed != nil {
			rewind = append(rewind, result.failed)
		}
	}
	if len(committable) != 0 {
		ctx, cancel := context.WithTimeout(work, c.timeout)
		if err := c.client.CommitRecords(ctx, committable...); err != nil {
			c.logger.ErrorContext(ctx, "commit command offsets failed", "error", err)
			rewind = rewind[:0]
			for _, records := range partitions {
				rewind = append(rewind, records[0])
			}
		}
		cancel()
	}
	c.rewind(rewind)
}

func (c *Consumer) processPartition(poll, work context.Context, records []*kgo.Record) partitionResult {
	var result partitionResult
	for _, record := range records {
		if poll.Err() != nil {
			break
		}
		ctx := (propagation.TraceContext{}).Extract(work, recordHeaders{record: record})
		if err := c.handler.Handle(ctx, record); err != nil {
			c.logger.ErrorContext(work, "handle command failed", "topic", record.Topic, "partition", record.Partition, "offset", record.Offset, "error", err)
			result.failed = record
			break
		}
		result.committable = record
	}
	return result
}

func (c *Consumer) rewind(records []*kgo.Record) {
	if len(records) == 0 {
		return
	}
	offsets := make(map[string]map[int32]kgo.EpochOffset)
	for _, record := range records {
		if offsets[record.Topic] == nil {
			offsets[record.Topic] = make(map[int32]kgo.EpochOffset)
		}
		offsets[record.Topic][record.Partition] = kgo.EpochOffset{Epoch: record.LeaderEpoch, Offset: record.Offset}
	}
	c.client.SetOffsets(offsets)
}
