package watchpositions

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/domainerror"
	"github.com/staff768/avito_tripgo_staff768/internal/grpc/trip/convert"
	"github.com/staff768/avito_tripgo_staff768/internal/usecase/trip/positions"
)

type usecase interface {
	Watch(context.Context, uuid.UUID) (*positions.Subscription, error)
}

type Handler struct{ uc usecase }

const finishDrainTimeout = time.Second

func New(uc usecase) *Handler { return &Handler{uc: uc} }

func (h *Handler) WatchTripPositions(req *tripv1.WatchTripPositionsRequest, stream grpc.ServerStreamingServer[tripv1.Position]) error {
	id, err := convert.ID(req.GetTripId(), "trip_id")
	if err != nil {
		return domainerror.Status(err)
	}
	ctx := stream.Context()
	sub, err := h.uc.Watch(ctx, id)
	if errors.Is(err, positions.ErrSubscriptionsClosed) {
		return status.Error(codes.Unavailable, "service is shutting down")
	}
	if err != nil {
		return domainerror.Status(err)
	}
	defer sub.Close()
	if err := stream.SendHeader(nil); err != nil {
		return err
	}
	sent := make(chan error, 1)
	go func() { sent <- sendPositions(ctx, stream, sub) }()
	select {
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case <-sub.Shutdown():
		return nil
	case <-sub.Done():
		if err := subscriptionStatus(sub); err != nil {
			return err
		}
		return drainPositions(ctx, sub.Shutdown(), sent)
	case err := <-sent:
		return err
	}
}

func drainPositions(ctx context.Context, shutdown <-chan struct{}, sent <-chan error) error {
	timer := time.NewTimer(finishDrainTimeout)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return status.FromContextError(ctx.Err()).Err()
	case <-shutdown:
		return nil
	case err := <-sent:
		return err
	case <-timer.C:
		return nil
	}
}

func sendPositions(ctx context.Context, stream grpc.ServerStreamingServer[tripv1.Position], sub *positions.Subscription) error {
	for {
		select {
		case <-ctx.Done():
			return status.FromContextError(ctx.Err()).Err()
		case <-sub.Shutdown():
			return nil
		case point, ok := <-sub.Updates():
			err := subscriptionStatus(sub)
			if err != nil || !ok {
				return err
			}
			if err := stream.Send(convert.Position(point)); err != nil {
				return err
			}
		}
	}
}

func subscriptionStatus(sub *positions.Subscription) error {
	if errors.Is(sub.Err(), positions.ErrSlowSubscriber) {
		return status.Error(codes.ResourceExhausted, "position stream buffer is full")
	}
	return nil
}
