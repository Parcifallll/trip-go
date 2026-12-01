package model

import (
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

type CreatePositionInput struct {
	TripID      uuid.UUID
	Coordinates trip.Coordinates
	RecordedAt  time.Time
}
