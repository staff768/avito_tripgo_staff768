package finish

import (
	"context"

	"github.com/google/uuid"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type publisher interface {
	TripCompleted(ctx context.Context, trip model.Trip)
}

type positionSubscriptions interface {
	LockUpdate(ctx context.Context, id uuid.UUID) (func(), error)
	TripFinished(id uuid.UUID)
}

type WithEvent struct {
	finish        *Usecase
	events        publisher
	subscriptions positionSubscriptions
}

func PublishAfter(finish *Usecase, events publisher, subscriptions positionSubscriptions) *WithEvent {
	return &WithEvent{finish: finish, events: events, subscriptions: subscriptions}
}

func (u *WithEvent) Execute(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	trip, err := u.finishWithSubscriptions(ctx, id)
	if err != nil {
		return model.Trip{}, err
	}
	u.events.TripCompleted(ctx, trip)
	return trip, nil
}

func (u *WithEvent) finishWithSubscriptions(ctx context.Context, id uuid.UUID) (model.Trip, error) {
	unlock, err := u.subscriptions.LockUpdate(ctx, id)
	if err != nil {
		return model.Trip{}, err
	}
	defer unlock()
	trip, err := u.finish.Execute(ctx, id)
	if err == nil {
		u.subscriptions.TripFinished(id)
	}
	return trip, err
}
