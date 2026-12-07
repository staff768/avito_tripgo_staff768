package tripcommands

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/staff768/avito_tripgo_staff768/internal/model"
)

type coordinates struct {
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

func (p coordinates) complete() bool { return p.Latitude != nil && p.Longitude != nil }

func decodeCommand(value []byte) (uuid.UUID, model.CreateTripParams, string, error) {
	var message struct {
		CommandID uuid.UUID   `json:"command_id"`
		UserID    uuid.UUID   `json:"user_id"`
		DriverID  uuid.UUID   `json:"driver_id"`
		Start     coordinates `json:"start_point"`
		End       coordinates `json:"end_point"`
		Price     *int64      `json:"price"`
		IssuedAt  *time.Time  `json:"issued_at"`
	}
	if err := json.Unmarshal(value, &message); err != nil {
		return uuid.Nil, model.CreateTripParams{}, "invalid_json", fmt.Errorf("decode create trip command: %w", err)
	}
	if message.CommandID == uuid.Nil || message.UserID == uuid.Nil || message.DriverID == uuid.Nil ||
		message.Price == nil || message.IssuedAt == nil || message.IssuedAt.IsZero() || !message.Start.complete() || !message.End.complete() {
		return uuid.Nil, model.CreateTripParams{}, "invalid_command", errors.New("required command fields are missing or invalid")
	}
	return message.CommandID, model.CreateTripParams{
		UserID: message.UserID, DriverID: message.DriverID, Price: *message.Price,
		StartLatitude: *message.Start.Latitude, StartLongitude: *message.Start.Longitude,
		EndLatitude: *message.End.Latitude, EndLongitude: *message.End.Longitude,
	}, "", nil
}
