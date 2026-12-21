package cache

import (
	"context"
	"log/slog"
	"time"
)

func (c *Cache) Start(ctx context.Context, logger *slog.Logger) func(context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(c.ttl)
		defer ticker.Stop()
		logger.InfoContext(ctx, "cache cleanup started")
		defer logger.InfoContext(ctx, "cache cleanup stopped")
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				c.cleanup(ctx)
			}
		}
	}()
	return func(stop context.Context) error {
		cancel()
		select {
		case <-done:
			return nil
		case <-stop.Done():
			return stop.Err()
		}
	}
}

func (c *Cache) cleanup(ctx context.Context) {
	now := time.Now()
	for i := range c.shards {
		if ctx.Err() != nil {
			return
		}
		s := &c.shards[i]
		s.mu.Lock()
		for _, element := range s.entries {
			if !now.Before(element.Value.(entry).expires) {
				c.evict(ctx, s, element, "ttl")
			}
		}
		s.mu.Unlock()
	}
}
