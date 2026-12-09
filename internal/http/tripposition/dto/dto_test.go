package dto_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/http/tripposition/dto"
)

func TestFromPositions_EmptyIsEmptyArray(t *testing.T) {
	raw, err := json.Marshal(dto.FromPositions(nil))
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if !strings.Contains(string(raw), `"positions":[]`) {
		t.Errorf("body = %s, want an empty positions array", raw)
	}
}

func TestFromPosition(t *testing.T) {
	tripID := uuid.MustParse("11111111-1111-1111-1111-111111111111")
	recordedAt := time.Date(2026, 11, 30, 12, 0, 5, 0, time.UTC)

	got := dto.FromPosition(position.Position{
		ID:          42,
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: 59.9350, Longitude: 30.3350},
		RecordedAt:  recordedAt,
	})

	if got.Id != 42 || got.TripId != tripID {
		t.Errorf("id/trip_id = %d/%s, want 42/%s", got.Id, got.TripId, tripID)
	}
	if got.Coordinates.Latitude != 59.9350 || got.Coordinates.Longitude != 30.3350 {
		t.Errorf("coordinates = %+v", got.Coordinates)
	}
	if !got.RecordedAt.Equal(recordedAt) {
		t.Errorf("recorded_at = %v, want %v", got.RecordedAt, recordedAt)
	}
}
