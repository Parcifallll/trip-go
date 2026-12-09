package position

import (
	"github.com/jackc/pgx/v5"

	domain "github.com/Parcifallll/trip-go/internal/domain/position"
)

var positionColumns = []string{colID, colTripID, colLatitude, colLongitude, colRecordedAt}

func scanPosition(row pgx.Row) (domain.Position, error) {
	var p domain.Position

	err := row.Scan(&p.ID, &p.TripID, &p.Coordinates.Latitude, &p.Coordinates.Longitude, &p.RecordedAt)
	if err != nil {
		return domain.Position{}, err
	}

	p.RecordedAt = p.RecordedAt.UTC()

	return p, nil
}
