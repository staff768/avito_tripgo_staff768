package addposition

import (
	"context"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type usecase interface {
	Save(context.Context, model.Position) (model.Position, error)
}

type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }

func (h *Handler) AddPosition(ctx context.Context, req *tripv1.AddPositionRequest) (*tripv1.Position, error) {
	input, err := convert.AddPosition(req)
	if err != nil {
		return nil, err
	}
	result, err := h.uc.Save(ctx, input)
	if err != nil {
		return nil, err
	}
	return convert.Position(result), nil
}
