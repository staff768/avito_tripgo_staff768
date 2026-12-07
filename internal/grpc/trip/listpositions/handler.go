package listpositions

import (
	"context"

	"github.com/google/uuid"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type usecase interface {
	List(context.Context, uuid.UUID) ([]model.Position, error)
}

type Handler struct{ uc usecase }

func New(uc usecase) *Handler { return &Handler{uc: uc} }

func (h *Handler) ListPositions(ctx context.Context, req *tripv1.ListPositionsRequest) (*tripv1.ListPositionsResponse, error) {
	input, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return nil, err
	}
	result, err := h.uc.List(ctx, input)
	if err != nil {
		return nil, err
	}
	response := &tripv1.ListPositionsResponse{Positions: make([]*tripv1.Position, 0, len(result))}
	for _, point := range result {
		response.Positions = append(response.Positions, convert.Position(point))
	}
	return response, nil
}
