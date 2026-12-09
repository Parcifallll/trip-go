package trip

import (
	"context"
	"fmt"

	"github.com/Masterminds/squirrel"

	domain "github.com/Parcifallll/trip-go/internal/domain/trip"
)

func (r *Repository) CountActive(ctx context.Context) (int64, error) {
	query, args, err := r.sb.Select("count(*)").
		From(tripsTable).
		Where(squirrel.Eq{"status": string(domain.StatusActive)}).
		ToSql()
	if err != nil {
		return 0, fmt.Errorf("build count active trips: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	var n int64
	if err := r.executor(ctx).QueryRow(ctx, query, args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("scan active trips count: %w", err)
	}

	return n, nil
}
