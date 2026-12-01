package position

import (
	"context"
	"fmt"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"

	domain "github.com/Parcifallll/trip-go/internal/domain/position"
)

func (r *Repository) ListByTrip(ctx context.Context, tripID uuid.UUID) ([]domain.Position, error) {
	query, args, err := r.sb.Select(positionColumns...).
		From(positionsTable).
		Where(squirrel.Eq{colTripID: tripID}).
		OrderBy(colRecordedAt+" ASC", colID+" ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("build select positions: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	rows, err := r.executor(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("select positions: %w", err)
	}
	defer rows.Close()

	positions := make([]domain.Position, 0)
	for rows.Next() {
		p, err := scanPosition(rows)
		if err != nil {
			return nil, fmt.Errorf("scan position: %w", err)
		}
		positions = append(positions, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate positions: %w", err)
	}

	return positions, nil
}
