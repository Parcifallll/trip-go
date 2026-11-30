package position_test

import (
	"errors"
	"math"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

var (
	tripID = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	now    = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	spb    = trip.Coordinates{Latitude: 59.9350, Longitude: 30.3350}
)

func TestNew(t *testing.T) {
	tests := []struct {
		name       string
		tripID     uuid.UUID
		coords     trip.Coordinates
		recordedAt time.Time
		wantField  string
	}{
		{
			name:       "valid position in the past",
			tripID:     tripID,
			coords:     spb,
			recordedAt: now.Add(-time.Hour),
		},
		{
			name:       "recorded exactly now",
			tripID:     tripID,
			coords:     spb,
			recordedAt: now,
		},
		{
			name:       "exactly one minute ahead is accepted",
			tripID:     tripID,
			coords:     spb,
			recordedAt: now.Add(position.MaxFutureSkew),
		},
		{
			name:       "more than one minute ahead is rejected",
			tripID:     tripID,
			coords:     spb,
			recordedAt: now.Add(position.MaxFutureSkew + time.Nanosecond),
			wantField:  "recorded_at",
		},
		{
			name:       "zero recorded_at is rejected",
			tripID:     tripID,
			coords:     spb,
			recordedAt: time.Time{},
			wantField:  "recorded_at",
		},
		{
			name:       "nil trip id is rejected",
			tripID:     uuid.Nil,
			coords:     spb,
			recordedAt: now,
			wantField:  "trip_id",
		},
		{
			name:       "latitude above range",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: 90.1, Longitude: 30},
			recordedAt: now,
			wantField:  "coordinates.latitude",
		},
		{
			name:       "latitude below range",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: -90.1, Longitude: 30},
			recordedAt: now,
			wantField:  "coordinates.latitude",
		},
		{
			name:       "latitude is NaN",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: math.NaN(), Longitude: 30},
			recordedAt: now,
			wantField:  "coordinates.latitude",
		},
		{
			name:       "longitude above range",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: 59, Longitude: 180.1},
			recordedAt: now,
			wantField:  "coordinates.longitude",
		},
		{
			name:       "longitude below range",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: 59, Longitude: -180.1},
			recordedAt: now,
			wantField:  "coordinates.longitude",
		},
		{
			name:       "boundary coordinates are accepted",
			tripID:     tripID,
			coords:     trip.Coordinates{Latitude: -90, Longitude: 180},
			recordedAt: now,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := position.New(tt.tripID, tt.coords, tt.recordedAt, now)

			if tt.wantField == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if got.TripID != tt.tripID {
					t.Errorf("trip_id = %v, want %v", got.TripID, tt.tripID)
				}
				if got.Coordinates != tt.coords {
					t.Errorf("coordinates = %v, want %v", got.Coordinates, tt.coords)
				}
				if !got.RecordedAt.Equal(tt.recordedAt) {
					t.Errorf("recorded_at = %v, want %v", got.RecordedAt, tt.recordedAt)
				}
				if got.ID != 0 {
					t.Errorf("id = %d, want 0 before the position is saved", got.ID)
				}
				return
			}

			var verr *trip.ValidationError
			if !errors.As(err, &verr) {
				t.Fatalf("error = %v, want *trip.ValidationError", err)
			}
			if verr.Field != tt.wantField {
				t.Errorf("field = %q, want %q", verr.Field, tt.wantField)
			}
		})
	}
}
