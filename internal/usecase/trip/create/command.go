package create

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type inbox interface {
	Claim(ctx context.Context, commandID, tripID uuid.UUID) (bool, error)
}

type CommandUsecase struct {
	create *Usecase
	inbox  inbox
}

func NewCommandUsecase(create *Usecase, inbox inbox) *CommandUsecase {
	return &CommandUsecase{create: create, inbox: inbox}
}

func (u *CommandUsecase) Execute(ctx context.Context, commandID uuid.UUID, params model.CreateTripParams) (bool, error) {
	tripID := uuid.New()
	var claimed bool
	var result model.Trip
	err := u.create.tx.Do(ctx, func(ctx context.Context) error {
		var err error
		claimed, err = u.inbox.Claim(ctx, commandID, tripID)
		if err != nil || !claimed {
			return err
		}
		entity, err := domain.New(params, tripID, u.create.clock.Now())
		if err != nil {
			return err
		}
		result, err = u.create.persist(ctx, entity)
		return err
	})
	if err != nil {
		return false, fmt.Errorf("process create trip command: %w", err)
	}
	if claimed {
		u.create.created(ctx, result)
	}
	return claimed, nil
}
