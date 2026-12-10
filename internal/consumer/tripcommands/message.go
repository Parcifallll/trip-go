package tripcommands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
)

type coordinatesDTO struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type createTripCommand struct {
	CommandID  uuid.UUID      `json:"command_id"`
	UserID     uuid.UUID      `json:"user_id"`
	DriverID   uuid.UUID      `json:"driver_id"`
	StartPoint coordinatesDTO `json:"start_point"`
	EndPoint   coordinatesDTO `json:"end_point"`
	Price      int64          `json:"price"`
	IssuedAt   time.Time      `json:"issued_at"`
}

var errMissingCommandID = errors.New("command_id is required")

// parse разбирает JSON команды. Бизнес-валидацию (координаты, цена, участники)
// делает домен при создании поездки, как и в HTTP-ручке.
func parse(value []byte) (model.CreateTripCommandInput, error) {
	var cmd createTripCommand

	dec := json.NewDecoder(bytes.NewReader(value))
	if err := dec.Decode(&cmd); err != nil {
		return model.CreateTripCommandInput{}, fmt.Errorf("decode command: %w", err)
	}

	if cmd.CommandID == uuid.Nil {
		return model.CreateTripCommandInput{}, errMissingCommandID
	}

	return model.CreateTripCommandInput{
		CommandID: cmd.CommandID,
		Trip: model.CreateTripInput{
			UserID:     cmd.UserID,
			DriverID:   cmd.DriverID,
			StartPoint: trip.Coordinates{Latitude: cmd.StartPoint.Latitude, Longitude: cmd.StartPoint.Longitude},
			EndPoint:   trip.Coordinates{Latitude: cmd.EndPoint.Latitude, Longitude: cmd.EndPoint.Longitude},
			Price:      cmd.Price,
		},
	}, nil
}
