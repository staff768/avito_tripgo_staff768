package trip

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

type Inbox struct {
	db      executor
	timeout time.Duration
}

func NewInbox(db executor, timeout time.Duration) *Inbox {
	return &Inbox{db: db, timeout: timeout}
}

func (r *Inbox) Claim(ctx context.Context, commandID, tripID uuid.UUID) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tag, err := r.db.Executor(ctx).Exec(ctx, `
		INSERT INTO processed_commands (command_id, trip_id)
		VALUES ($1, $2) ON CONFLICT (command_id) DO NOTHING`, commandID, tripID)
	if err != nil {
		return false, fmt.Errorf("claim command: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
