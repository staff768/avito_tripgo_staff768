package create

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/google/uuid"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type Usecase struct {
	cache    invalidator
	tx       txManager
	trips    tripRepository
	history  historyRepository
	clock    clock
	observer observer
	logger   *slog.Logger
}

func New(tx txManager, cache invalidator, trips tripRepository, history historyRepository, clock clock, observer observer, logger *slog.Logger) *Usecase {
	return &Usecase{tx: tx, cache: cache, trips: trips, history: history, clock: clock, observer: observer, logger: logger}
}

func (u *Usecase) Execute(ctx context.Context, params model.CreateTripParams) (model.Trip, error) {
	entity, err := domain.New(params, uuid.New(), u.clock.Now())
	if err != nil {
		return model.Trip{}, err
	}
	var result model.Trip
	err = u.tx.Do(ctx, func(ctx context.Context) error {
		var err error
		result, err = u.persist(ctx, entity)
		return err
	})
	if err != nil {
		return model.Trip{}, fmt.Errorf("create trip: %w", err)
	}
	u.created(ctx, result)
	return result, nil
}

func (u *Usecase) persist(ctx context.Context, entity domain.Trip) (model.Trip, error) {
	result, err := u.trips.Create(ctx, entity.Model())
	if err != nil {
		return model.Trip{}, fmt.Errorf("save trip: %w", err)
	}
	reason := "trip created"
	return result, u.history.Add(ctx, model.StatusChange{
		TripID: result.ID, ToStatus: result.Status, Reason: &reason, ChangedAt: result.StartedAt,
	})
}

func (u *Usecase) created(ctx context.Context, result model.Trip) {
	u.cache.Invalidate(result.ID)
	u.observer.Created(ctx)
	u.logger.InfoContext(ctx, "trip created", "trip_id", result.ID.String())
}
