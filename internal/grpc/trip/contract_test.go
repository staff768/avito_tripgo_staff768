//go:generate go tool mockgen -source contract_test.go -destination mocks_test.go -package trip
package trip

import (
	"context"

	"github.com/google/uuid"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type tripCreator interface {
	Execute(context.Context, model.CreateTripParams) (model.Trip, error)
}

type tripOperator interface {
	Execute(context.Context, uuid.UUID) (model.Trip, error)
}

type positionUsecase interface {
	Save(context.Context, model.Position) (model.Position, error)
	List(context.Context, uuid.UUID) ([]model.Position, error)
}

var (
	_ tripCreator     = (*MocktripCreator)(nil)
	_ tripOperator    = (*MocktripOperator)(nil)
	_ positionUsecase = (*MockpositionUsecase)(nil)
)
