package positions

import (
	"context"

	"github.com/google/uuid"
)

type tripUpdate struct {
	busy chan struct{}
	refs int
}

func (h *Subscriptions) LockUpdate(ctx context.Context, id uuid.UUID) (func(), error) {
	h.mu.Lock()
	update := h.updates[id]
	if update == nil {
		update = &tripUpdate{busy: make(chan struct{}, 1)}
		h.updates[id] = update
	}
	update.refs++
	h.mu.Unlock()

	select {
	case update.busy <- struct{}{}:
		return func() {
			<-update.busy
			h.releaseUpdate(id, update)
		}, nil
	case <-ctx.Done():
		h.releaseUpdate(id, update)
		return nil, ctx.Err()
	}
}

func (h *Subscriptions) releaseUpdate(id uuid.UUID, update *tripUpdate) {
	h.mu.Lock()
	defer h.mu.Unlock()
	update.refs--
	if update.refs == 0 {
		delete(h.updates, id)
	}
}
