package trip

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"

	"github.com/Parcifallll/trip-go/internal/model"
)

const (
	silentSinceExpr = "COALESCE(" + colLastPositionAt + ", " + colStartedAt + ")"
	activeCondition = colStatus + " = 'active'"
)

func (r *Repository) ListStale(ctx context.Context, staleAfter time.Duration) ([]model.StaleTrip, error) {
	query, args, err := r.sb.Select(colID, colDriverID, silentSinceExpr).
		From(tripsTable).
		Where(squirrel.Expr(activeCondition)).
		Where(squirrel.Expr(silentSinceExpr+" < now() - make_interval(secs => ?)", staleAfter.Seconds())).
		OrderBy(silentSinceExpr+" ASC", colID+" ASC").
		ToSql()
	if err != nil {
		return nil, fmt.Errorf("build select stale trips: %w", err)
	}

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	rows, err := r.executor(ctx).Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("select stale trips: %w", err)
	}
	defer rows.Close()

	trips := make([]model.StaleTrip, 0)
	for rows.Next() {
		var s model.StaleTrip
		if err := rows.Scan(&s.TripID, &s.DriverID, &s.SilentSince); err != nil {
			return nil, fmt.Errorf("scan stale trip: %w", err)
		}
		s.SilentSince = s.SilentSince.UTC()
		trips = append(trips, s)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate stale trips: %w", err)
	}

	return trips, nil
}
