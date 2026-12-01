package trip

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"
	"github.com/google/uuid"
)

func (r *Repository) UpdateLastPositionAt(ctx context.Context, id uuid.UUID, at time.Time) error {
	at = at.UTC()

	query, args, err := r.sb.Update(tripsTable).
		Set(colLastPositionAt, at).
		Set(colUpdatedAt, squirrelNow()).
		Where(eqID(id)).
		Where(squirrel.Or{
			squirrel.Eq{colLastPositionAt: nil},
			squirrel.Lt{colLastPositionAt: at},
		}).
		ToSql()
	if err != nil {
		return fmt.Errorf("build update last position: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	if _, err := r.executor(ctx).Exec(ctx, query, args...); err != nil {
		return fmt.Errorf("update last position: %w", err)
	}

	return nil
}
