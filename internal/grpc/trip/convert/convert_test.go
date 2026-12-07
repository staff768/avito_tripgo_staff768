package convert

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

func TestTripOptionalTimes(t *testing.T) {
	zero := time.Time{}
	result := Trip(model.Trip{FinishedAt: &zero})
	if result.GetStartedAt() != nil || result.GetFinishedAt() != nil || result.GetLastPositionAt() != nil ||
		result.GetStatus() != tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED {
		t.Fatalf("zero trip timestamps and status: %v", result)
	}
}

func TestPositionRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 7, 12, 0, 0, 123, time.UTC)
	point := model.Position{ID: 1, TripID: uuid.New(), Latitude: 70, Longitude: 40, RecordedAt: at}
	encoded := Position(point)
	got, err := AddPosition(&tripv1.AddPositionRequest{
		TripId: encoded.GetTripId(), Coordinates: encoded.GetCoordinates(), RecordedAt: encoded.GetRecordedAt(),
	})
	point.ID = 0
	if err != nil || got != point {
		t.Fatalf("position = %+v, error = %v", got, err)
	}
	for _, req := range []*tripv1.AddPositionRequest{
		nil,
		{TripId: point.TripID.String(), Coordinates: encoded.GetCoordinates()},
		{TripId: point.TripID.String(), Coordinates: encoded.GetCoordinates(), RecordedAt: &timestamppb.Timestamp{Nanos: -1}},
	} {
		if _, err := AddPosition(req); err == nil {
			t.Fatalf("accepted invalid request %v", req)
		}
	}
}
