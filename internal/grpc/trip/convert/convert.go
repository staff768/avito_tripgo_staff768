package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	domain "github.com/staff768/avito_tripgo_staff768/internal/domain/trip"
	tripv1 "github.com/staff768/avito_tripgo_staff768/internal/generated/trip/v1"
	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

func ID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil || id == uuid.Nil {
		return uuid.Nil, &domain.ValidationError{Field: field, Reason: "must be a non-empty uuid"}
	}
	return id, nil
}

func CreateParams(req *tripv1.CreateTripRequest) (model.CreateTripParams, error) {
	userID, err := ID(req.GetUserId(), "user_id")
	if err != nil {
		return model.CreateTripParams{}, err
	}
	driverID, err := ID(req.GetDriverId(), "driver_id")
	if err != nil {
		return model.CreateTripParams{}, err
	}
	start, end := req.GetStartPoint(), req.GetEndPoint()
	if start == nil || end == nil {
		return model.CreateTripParams{}, &domain.ValidationError{Field: "points", Reason: "start_point and end_point are required"}
	}
	return model.CreateTripParams{
		UserID: userID, DriverID: driverID, Price: req.GetPrice(),
		StartLatitude: start.GetLatitude(), StartLongitude: start.GetLongitude(),
		EndLatitude: end.GetLatitude(), EndLongitude: end.GetLongitude(),
	}, nil
}

func AddPosition(req *tripv1.AddPositionRequest) (model.Position, error) {
	id, err := ID(req.GetTripId(), "trip_id")
	if err != nil {
		return model.Position{}, err
	}
	point, at := req.GetCoordinates(), req.GetRecordedAt()
	if point == nil {
		return model.Position{}, &domain.ValidationError{Field: "coordinates", Reason: "are required"}
	}
	if at == nil || at.CheckValid() != nil {
		return model.Position{}, &domain.ValidationError{Field: "recorded_at", Reason: "must be a valid timestamp"}
	}
	return model.Position{TripID: id, Latitude: point.GetLatitude(), Longitude: point.GetLongitude(), RecordedAt: at.AsTime()}, nil
}

func Trip(value model.Trip) *tripv1.Trip {
	var status tripv1.TripStatus
	switch value.Status {
	case domain.StatusActive:
		status = tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case domain.StatusCompleted:
		status = tripv1.TripStatus_TRIP_STATUS_COMPLETED
	}
	return &tripv1.Trip{
		Id: value.ID.String(), UserId: value.UserID.String(), DriverId: value.DriverID.String(),
		Price: value.Price, Status: status,
		StartPoint: &tripv1.Coordinates{Latitude: value.StartLatitude, Longitude: value.StartLongitude},
		EndPoint:   &tripv1.Coordinates{Latitude: value.EndLatitude, Longitude: value.EndLongitude},
		StartedAt:  timestamp(&value.StartedAt), FinishedAt: timestamp(value.FinishedAt),
		LastPositionAt: timestamp(value.LastPositionAt),
	}
}

func Position(value model.Position) *tripv1.Position {
	return &tripv1.Position{
		Id: value.ID, TripId: value.TripID.String(), RecordedAt: timestamp(&value.RecordedAt),
		Coordinates: &tripv1.Coordinates{Latitude: value.Latitude, Longitude: value.Longitude},
	}
}

func timestamp(value *time.Time) *timestamppb.Timestamp {
	if value == nil || value.IsZero() {
		return nil
	}
	return timestamppb.New(*value)
}
