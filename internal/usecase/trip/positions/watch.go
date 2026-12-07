package positions

import (
	"context"

	"github.com/google/uuid"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type tripGetter interface {
	Execute(ctx context.Context, id uuid.UUID) (model.Trip, error)
}

type LiveUsecase struct {
	*Usecase
	trips         tripGetter
	subscriptions *Subscriptions
}

func WithSubscriptions(usecase *Usecase, trips tripGetter, subscriptions *Subscriptions) *LiveUsecase {
	return &LiveUsecase{Usecase: usecase, trips: trips, subscriptions: subscriptions}
}

func (u *LiveUsecase) Save(ctx context.Context, point model.Position) (model.Position, error) {
	unlock, err := u.subscriptions.LockUpdate(ctx, point.TripID)
	if err != nil {
		return model.Position{}, err
	}
	defer unlock()
	saved, err := u.Usecase.Save(ctx, point)
	if err != nil {
		return model.Position{}, err
	}
	u.subscriptions.Publish(saved)
	return saved, nil
}

func (u *LiveUsecase) Watch(ctx context.Context, id uuid.UUID) (*Subscription, error) {
	sub, err := u.subscriptions.subscribe(id)
	if err != nil {
		return nil, err
	}
	trip, err := u.trips.Execute(ctx, id)
	if err == nil && trip.Status != domain.StatusCompleted {
		return sub, nil
	}
	sub.Close()
	if err != nil {
		return nil, err
	}
	return nil, domain.ErrTripCompleted
}
