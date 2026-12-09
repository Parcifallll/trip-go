package position

import (
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

const MaxFutureSkew = time.Minute

const reasonEmpty = "must not be empty"

type Position struct {
	ID          int64
	TripID      uuid.UUID
	Coordinates trip.Coordinates
	RecordedAt  time.Time
}

func New(tripID uuid.UUID, coordinates trip.Coordinates, recordedAt, now time.Time) (Position, error) {
	p := Position{
		TripID:      tripID,
		Coordinates: coordinates,
		RecordedAt:  recordedAt,
	}
	if err := p.Validate(now); err != nil {
		return Position{}, err
	}
	return p, nil
}

func (p *Position) Validate(now time.Time) error {
	if p.TripID == uuid.Nil {
		return &trip.ValidationError{Field: "trip_id", Reason: reasonEmpty}
	}
	if err := p.Coordinates.Validate("coordinates"); err != nil {
		return err
	}
	if p.RecordedAt.IsZero() {
		return &trip.ValidationError{Field: "recorded_at", Reason: reasonEmpty}
	}

	if p.RecordedAt.After(now.Add(MaxFutureSkew)) {
		return &trip.ValidationError{
			Field:  "recorded_at",
			Reason: fmt.Sprintf("must not be more than %s in the future", MaxFutureSkew),
		}
	}
	return nil
}
