package finish

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type usecase interface {
	Execute(context.Context, uuid.UUID) (model.Trip, error)
}

type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }

func (h *Handler) FinishTrip(ctx context.Context, req *tripv1.FinishTripRequest) (*tripv1.Trip, error) {
	input, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	result, err := h.uc.Execute(ctx, input)
	if err != nil {
		return nil, err
	}
	return convert.Trip(result), nil
}
