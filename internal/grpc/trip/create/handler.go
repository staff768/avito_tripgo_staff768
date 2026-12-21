package create

import (
	"context"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type usecase interface {
	Execute(context.Context, model.CreateTripParams) (model.Trip, error)
}

type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }

func (h *Handler) CreateTrip(ctx context.Context, req *tripv1.CreateTripRequest) (*tripv1.Trip, error) {
	input, err := convert.CreateParams(req)
	if err != nil {
		return nil, err
	}
	result, err := h.uc.Execute(ctx, input)
	if err != nil {
		return nil, err
	}
	return convert.Trip(result), nil
}
