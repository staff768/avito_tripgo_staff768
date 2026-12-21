package cache

import (
	"container/list"
	"context"
	"fmt"
	"hash/maphash"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/staff768/avito_tripgo_staff768/internal/config"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type repository interface {
	GetByID(context.Context, uuid.UUID) (model.Trip, error)
}

type Cache struct {
	repo      repository
	seed      maphash.Seed
	shards    []shard
	ttl       time.Duration
	requests  metric.Int64Counter
	evictions metric.Int64Counter
}

type shard struct {
	mu       sync.Mutex
	capacity int
	entries  map[uuid.UUID]*list.Element
	lru      list.List
	flights  map[uuid.UUID]*flight
}

type entry struct {
	trip    model.Trip
	expires time.Time
}

type flight struct {
	done chan struct{}
	trip model.Trip
	err  error
}

func New(repo repository, cfg config.Cache, mp metric.MeterProvider) (*Cache, error) {
	c := &Cache{repo: repo, seed: maphash.MakeSeed(), ttl: cfg.TTL, shards: make([]shard, cfg.Shards)}
	for i := range c.shards {
		s := &c.shards[i]
		s.capacity = cfg.MaxEntries / cfg.Shards
		if i < cfg.MaxEntries%cfg.Shards {
			s.capacity++
		}
		s.entries = make(map[uuid.UUID]*list.Element)
		s.flights = make(map[uuid.UUID]*flight)
	}
	meter := mp.Meter("tripgo/cache")
	var err error
	c.requests, err = meter.Int64Counter("tripgo.cache.requests")
	if err != nil {
		return nil, fmt.Errorf("create cache requests: %w", err)
	}
	c.evictions, err = meter.Int64Counter("tripgo.cache.evictions")
	if err != nil {
		return nil, fmt.Errorf("create cache evictions: %w", err)
	}
	_, err = meter.Int64ObservableGauge("tripgo.cache.size", metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
		o.Observe(c.size())
		return nil
	}))
	if err != nil {
		return nil, fmt.Errorf("create cache size: %w", err)
	}
	return c, nil
}

func (c *Cache) shard(id uuid.UUID) *shard {
	return &c.shards[maphash.Bytes(c.seed, id[:])%uint64(len(c.shards))]
}

func (c *Cache) size() int64 {
	var total int64
	for i := range c.shards {
		s := &c.shards[i]
		s.mu.Lock()
		total += int64(len(s.entries))
		s.mu.Unlock()
	}
	return total
}

func (c *Cache) GetByID(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	if err := ctx.Err(); err != nil {
		return model.Trip{}, err
	}
	s := c.shard(id)
	s.mu.Lock()
	if element := s.entries[id]; element != nil {
		item := element.Value.(entry)
		if time.Now().Before(item.expires) {
			s.lru.MoveToFront(element)
			s.mu.Unlock()
			c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "hit")))
			return clone(item.trip), nil
		}
		c.evict(ctx, s, element, "ttl")
	}
	f := s.flights[id]
	leader := f == nil
	if leader {
		f = &flight{done: make(chan struct{})}
		s.flights[id] = f
	}
	s.mu.Unlock()
	c.requests.Add(ctx, 1, metric.WithAttributes(attribute.String("result", "miss")))
	if leader {
		c.load(ctx, s, id, f)
	} else {
		select {
		case <-ctx.Done():
			return model.Trip{}, ctx.Err()
		case <-f.done:
		}
	}
	return clone(f.trip), f.err
}

func (c *Cache) load(ctx context.Context, s *shard, id uuid.UUID, f *flight) {
	f.trip, f.err = c.repo.GetByID(ctx, id)
	s.mu.Lock()
	defer s.mu.Unlock()
	defer close(f.done)
	if s.flights[id] != f {
		return
	}
	delete(s.flights, id)
	if f.err != nil {
		return
	}
	now := time.Now()
	if s.lru.Len() >= s.capacity {
		oldest := s.lru.Back()
		reason := "size"
		if !now.Before(oldest.Value.(entry).expires) {
			reason = "ttl"
		}
		c.evict(ctx, s, oldest, reason)
	}
	s.entries[id] = s.lru.PushFront(entry{trip: f.trip, expires: now.Add(c.ttl)})
}

func clone(trip model.Trip) model.Trip {
	if trip.LastPositionAt != nil {
		trip.LastPositionAt = new(*trip.LastPositionAt)
	}
	if trip.FinishedAt != nil {
		trip.FinishedAt = new(*trip.FinishedAt)
	}
	return trip
}

func (s *shard) remove(element *list.Element) {
	delete(s.entries, element.Value.(entry).trip.ID)
	s.lru.Remove(element)
}

func (c *Cache) evict(ctx context.Context, s *shard, element *list.Element, reason string) {
	s.remove(element)
	c.evictions.Add(ctx, 1, metric.WithAttributes(attribute.String("reason", reason)))
}

func (c *Cache) Invalidate(id uuid.UUID) {
	s := c.shard(id)
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.flights, id)
	if element := s.entries[id]; element != nil {
		s.remove(element)
	}
}
