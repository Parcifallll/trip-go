package dto

import (
	"github.com/Parcifallll/trip-go/internal/domain/position"
	api "github.com/Parcifallll/trip-go/internal/generated"
)

func FromPosition(p position.Position) api.TripPosition {
	return api.TripPosition{
		Id:          p.ID,
		TripId:      p.TripID,
		Coordinates: api.Coordinates{Latitude: p.Coordinates.Latitude, Longitude: p.Coordinates.Longitude},
		RecordedAt:  p.RecordedAt,
	}
}

func FromPositions(positions []position.Position) api.TripPositionsResponse {
	items := make([]api.TripPosition, 0, len(positions))
	for _, p := range positions {
		items = append(items, FromPosition(p))
	}

	return api.TripPositionsResponse{Positions: items}
}
