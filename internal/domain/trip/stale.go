package trip

import (
	"context"
	"fmt"
	"time"

	"github.com/Masterminds/squirrel"

	domain "github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
)

// silentSinceExpr is the moment the device was last heard from: the last position,
// or the trip start if there were none. The same text is used in SELECT, WHERE and ORDER BY,
// so an expression index can serve all three.
const silentSinceExpr = "COALESCE(" + colLastPositionAt + ", " + colStartedAt + ")"

// ListStale returns active trips that have been silent for longer than staleAfter,
// the ones silent for the longest time first (ties are broken by id to keep the order stable).
//
// The time condition is evaluated by the database against its own now(),
// so the service never reads trips just to filter them in Go and all pods share one clock.
// There is deliberately no LIMIT: batching is an optional extension of the lab.
func (r *Repository) ListStale(ctx context.Context, staleAfter time.Duration) ([]model.StaleTrip, error) {
	query, args, err := r.sb.Select(colID, colDriverID, silentSinceExpr).
		From(tripsTable).
		Where(squirrel.Eq{colStatus: string(domain.StatusActive)}).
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
