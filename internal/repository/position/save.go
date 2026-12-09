package position

import (
	"context"
	"fmt"

	domain "github.com/Parcifallll/trip-go/internal/domain/position"
)

func (r *Repository) Save(ctx context.Context, p domain.Position) (domain.Position, error) {
	query, args, err := r.sb.Insert(positionsTable).
		Columns(colTripID, colLatitude, colLongitude, colRecordedAt).
		Values(p.TripID, p.Coordinates.Latitude, p.Coordinates.Longitude, p.RecordedAt.UTC()).
		Suffix("RETURNING " + colID).
		ToSql()
	if err != nil {
		return domain.Position{}, fmt.Errorf("build insert position: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if err := r.executor(ctx).QueryRow(ctx, query, args...).Scan(&p.ID); err != nil {
		return domain.Position{}, fmt.Errorf("insert position: %w", err)
	}

	return p, nil
}
