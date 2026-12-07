package positions

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

var (
	ErrSlowSubscriber      = errors.New("position subscriber buffer is full")
	ErrSubscriptionsClosed = errors.New("position subscriptions are shutting down")
)

type Subscriptions struct {
	mu       sync.Mutex
	trips    map[uuid.UUID]map[*Subscription]struct{}
	updates  map[uuid.UUID]*tripUpdate
	capacity int
	shutdown chan struct{}
}

func NewSubscriptions(capacity int) *Subscriptions {
	return &Subscriptions{
		trips: make(map[uuid.UUID]map[*Subscription]struct{}), updates: make(map[uuid.UUID]*tripUpdate),
		capacity: capacity, shutdown: make(chan struct{}),
	}
}

type Subscription struct {
	hub     *Subscriptions
	tripID  uuid.UUID
	updates chan model.Position
	done    chan struct{}
	err     error
}

func (s *Subscription) Updates() <-chan model.Position { return s.updates }
func (s *Subscription) Done() <-chan struct{}          { return s.done }
func (s *Subscription) Shutdown() <-chan struct{}      { return s.hub.shutdown }

func (s *Subscription) Err() error {
	select {
	case <-s.done:
		return s.err
	default:
		return nil
	}
}

func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.hub.remove(s, nil)
}

func (h *Subscriptions) subscribe(id uuid.UUID) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-h.shutdown:
		return nil, ErrSubscriptionsClosed
	default:
	}
	if h.trips[id] == nil {
		h.trips[id] = make(map[*Subscription]struct{})
	}
	sub := &Subscription{hub: h, tripID: id, updates: make(chan model.Position, h.capacity), done: make(chan struct{})}
	h.trips[id][sub] = struct{}{}
	return sub, nil
}

func (h *Subscriptions) Publish(point model.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.trips[point.TripID] {
		select {
		case sub.updates <- point:
		default:
			h.remove(sub, ErrSlowSubscriber)
		}
	}
}

func (h *Subscriptions) remove(sub *Subscription, err error) {
	subs := h.trips[sub.tripID]
	if _, ok := subs[sub]; !ok {
		return
	}
	delete(subs, sub)
	if len(subs) == 0 {
		delete(h.trips, sub.tripID)
	}
	sub.err = err
	close(sub.done)
	close(sub.updates)
}

func (h *Subscriptions) TripFinished(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.trips[id] {
		h.remove(sub, nil)
	}
}

func (h *Subscriptions) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	select {
	case <-h.shutdown:
		return
	default:
		close(h.shutdown)
	}
	for _, subs := range h.trips {
		for sub := range subs {
			h.remove(sub, nil)
		}
	}
}
