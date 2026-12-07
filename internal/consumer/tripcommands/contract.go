//go:generate go tool mockgen -source contract.go -destination mocks_test.go -package tripcommands
package tripcommands

import (
	"context"

	"github.com/google/uuid"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type usecase interface {
	Execute(ctx context.Context, commandID uuid.UUID, params model.CreateTripParams) (bool, error)
}

type dlqWriter interface {
	Write(ctx context.Context, record *kgo.Record) error
}
