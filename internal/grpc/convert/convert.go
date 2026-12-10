package convert

import (
	"time"

	"github.com/google/uuid"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
)

const (
	reasonRequired = "is required"
	reasonBadUUID  = "must be a valid UUID"
	reasonBadTime  = "must be a valid timestamp"
)

func Trip(t trip.Trip) *tripv1.Trip {
	return &tripv1.Trip{
		Id:             t.ID.String(),
		UserId:         t.UserID.String(),
		DriverId:       t.DriverID.String(),
		StartPoint:     fromCoordinates(t.StartPoint),
		EndPoint:       fromCoordinates(t.EndPoint),
		Price:          t.Price,
		Status:         fromStatus(t.Status),
		StartedAt:      timestamppb.New(t.StartedAt),
		FinishedAt:     optionalTimestamp(t.FinishedAt),
		LastPositionAt: optionalTimestamp(t.LastPositionAt),
	}
}

func Position(p position.Position) *tripv1.Position {
	return &tripv1.Position{
		Id:          p.ID,
		TripId:      p.TripID.String(),
		Coordinates: fromCoordinates(p.Coordinates),
		RecordedAt:  timestamppb.New(p.RecordedAt),
	}
}

func Positions(positions []position.Position) []*tripv1.Position {
	items := make([]*tripv1.Position, 0, len(positions))
	for _, p := range positions {
		items = append(items, Position(p))
	}

	return items
}

func Coordinates(c *tripv1.Coordinates, field string) (trip.Coordinates, error) {
	if c == nil {
		return trip.Coordinates{}, &trip.ValidationError{Field: field, Reason: reasonRequired}
	}

	return trip.Coordinates{Latitude: c.GetLatitude(), Longitude: c.GetLongitude()}, nil
}

func UUID(value, field string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, &trip.ValidationError{Field: field, Reason: reasonBadUUID}
	}

	return id, nil
}

func RequiredTime(ts *timestamppb.Timestamp, field string) (time.Time, error) {
	if ts == nil {
		return time.Time{}, &trip.ValidationError{Field: field, Reason: reasonRequired}
	}

	return validTime(ts, field)
}

func OptionalTime(ts *timestamppb.Timestamp, field string) (*time.Time, error) {
	if ts == nil {
		return nil, nil
	}

	t, err := validTime(ts, field)
	if err != nil {
		return nil, err
	}

	return &t, nil
}

func validTime(ts *timestamppb.Timestamp, field string) (time.Time, error) {
	if err := ts.CheckValid(); err != nil {
		return time.Time{}, &trip.ValidationError{Field: field, Reason: reasonBadTime}
	}

	return ts.AsTime(), nil
}

func fromCoordinates(c trip.Coordinates) *tripv1.Coordinates {
	return &tripv1.Coordinates{Latitude: c.Latitude, Longitude: c.Longitude}
}

func fromStatus(s trip.Status) tripv1.TripStatus {
	switch s {
	case trip.StatusActive:
		return tripv1.TripStatus_TRIP_STATUS_ACTIVE
	case trip.StatusCompleted:
		return tripv1.TripStatus_TRIP_STATUS_COMPLETED
	default:
		return tripv1.TripStatus_TRIP_STATUS_UNSPECIFIED
	}
}

func optionalTimestamp(t *time.Time) *timestamppb.Timestamp {
	if t == nil {
		return nil
	}

	return timestamppb.New(*t)
}
