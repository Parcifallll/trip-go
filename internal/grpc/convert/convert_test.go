package convert_test

import (
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	"github.com/Parcifallll/trip-go/internal/grpc/convert"
)

var (
	tripID    = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	userID    = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	driverID  = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	startedAt = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
)

func activeTrip() trip.Trip {
	return trip.Trip{
		ID:         tripID,
		UserID:     userID,
		DriverID:   driverID,
		StartPoint: trip.Coordinates{Latitude: 59.9398, Longitude: 30.3146},
		EndPoint:   trip.Coordinates{Latitude: 59.9290, Longitude: 30.3626},
		Price:      1450,
		Status:     trip.StatusActive,
		StartedAt:  startedAt,
	}
}

func TestTrip_ActiveHasNoOptionalTimes(t *testing.T) {
	got := convert.Trip(activeTrip())

	if got.GetId() != tripID.String() || got.GetUserId() != userID.String() || got.GetDriverId() != driverID.String() {
		t.Errorf("ids are not converted: %v", got)
	}
	if got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_ACTIVE {
		t.Errorf("status = %v, want ACTIVE", got.GetStatus())
	}
	if got.GetPrice() != 1450 {
		t.Errorf("price = %d, want 1450", got.GetPrice())
	}
	if got.GetFinishedAt() != nil || got.GetLastPositionAt() != nil {
		t.Errorf("empty optional times must stay nil: %v", got)
	}
	if !got.GetStartedAt().AsTime().Equal(startedAt) {
		t.Errorf("started_at = %v, want %v", got.GetStartedAt().AsTime(), startedAt)
	}
	if got.GetStartPoint().GetLatitude() != 59.9398 || got.GetEndPoint().GetLongitude() != 30.3626 {
		t.Errorf("coordinates are not converted: %v", got)
	}
}

func TestTrip_CompletedHasTimes(t *testing.T) {
	finished := startedAt.Add(18 * time.Minute)
	last := startedAt.Add(17 * time.Minute)

	src := activeTrip()
	src.Status = trip.StatusCompleted
	src.FinishedAt = &finished
	src.LastPositionAt = &last

	got := convert.Trip(src)

	if got.GetStatus() != tripv1.TripStatus_TRIP_STATUS_COMPLETED {
		t.Errorf("status = %v, want COMPLETED", got.GetStatus())
	}
	if !got.GetFinishedAt().AsTime().Equal(finished) || !got.GetLastPositionAt().AsTime().Equal(last) {
		t.Errorf("times are not converted: %v", got)
	}
}

func TestTrip_UnknownStatusIsUnspecified(t *testing.T) {
	src := activeTrip()
	src.Status = "weird"

	if got := convert.Trip(src).GetStatus(); got != tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED {
		t.Errorf("status = %v, want UNSPECIFIED", got)
	}
}

func TestPosition(t *testing.T) {
	src := position.Position{
		ID:          7,
		TripID:      tripID,
		Coordinates: trip.Coordinates{Latitude: 1, Longitude: 2},
		RecordedAt:  startedAt,
	}

	got := convert.Position(src)

	if got.GetId() != 7 || got.GetTripId() != tripID.String() {
		t.Errorf("position = %v", got)
	}
	if got.GetCoordinates().GetLatitude() != 1 || got.GetCoordinates().GetLongitude() != 2 {
		t.Errorf("coordinates = %v", got.GetCoordinates())
	}
	if !got.GetRecordedAt().AsTime().Equal(startedAt) {
		t.Errorf("recorded_at = %v, want %v", got.GetRecordedAt().AsTime(), startedAt)
	}
}

func TestPositions_NilGivesEmptyList(t *testing.T) {
	got := convert.Positions(nil)

	if got == nil || len(got) != 0 {
		t.Errorf("got %v, want an empty non-nil list", got)
	}
}

func TestCoordinates(t *testing.T) {
	got, err := convert.Coordinates(&tripv1.Coordinates{Latitude: 10, Longitude: 20}, "start_point")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != (trip.Coordinates{Latitude: 10, Longitude: 20}) {
		t.Errorf("got %v", got)
	}

	assertValidation(t, "start_point", func() error {
		_, err := convert.Coordinates(nil, "start_point")
		return err
	})
}

func TestUUID(t *testing.T) {
	got, err := convert.UUID(tripID.String(), "trip_id")
	if err != nil || got != tripID {
		t.Fatalf("got %v, %v", got, err)
	}

	assertValidation(t, "trip_id", func() error {
		_, err := convert.UUID("not-a-uuid", "trip_id")
		return err
	})
	assertValidation(t, "trip_id", func() error {
		_, err := convert.UUID("", "trip_id")
		return err
	})
}

func TestRequiredTime(t *testing.T) {
	got, err := convert.RequiredTime(timestamppb.New(startedAt), "recorded_at")
	if err != nil || !got.Equal(startedAt) {
		t.Fatalf("got %v, %v", got, err)
	}

	assertValidation(t, "recorded_at", func() error {
		_, err := convert.RequiredTime(nil, "recorded_at")
		return err
	})
	assertValidation(t, "recorded_at", func() error {
		_, err := convert.RequiredTime(&timestamppb.Timestamp{Seconds: 1 << 60}, "recorded_at")
		return err
	})
}

func TestOptionalTime(t *testing.T) {
	got, err := convert.OptionalTime(nil, "from")
	if err != nil || got != nil {
		t.Fatalf("nil input: got %v, %v, want nil, nil", got, err)
	}

	got, err = convert.OptionalTime(timestamppb.New(startedAt), "from")
	if err != nil || got == nil || !got.Equal(startedAt) {
		t.Fatalf("got %v, %v", got, err)
	}

	assertValidation(t, "from", func() error {
		_, err := convert.OptionalTime(&timestamppb.Timestamp{Seconds: 1 << 60}, "from")
		return err
	})
}

func assertValidation(t *testing.T, field string, fn func() error) {
	t.Helper()

	var validationErr *trip.ValidationError
	if err := fn(); !errors.As(err, &validationErr) || validationErr.Field != field {
		t.Errorf("error = %v, want a validation error for %q", err, field)
	}
}
