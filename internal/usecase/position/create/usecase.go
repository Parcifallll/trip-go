package create

import (
	"context"
	"fmt"
	"time"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/model"
)

type UseCase struct {
	trips     tripRepository
	positions positionRepository
	tx        txManager
	canceller staleCheckCanceller
	metrics   metrics
	now       func() time.Time
}

func New(
	trips tripRepository,
	positions positionRepository,
	tx txManager,
	canceller staleCheckCanceller,
	metrics metrics,
	now func() time.Time,
) *UseCase {
	return &UseCase{
		trips:     trips,
		positions: positions,
		tx:        tx,
		canceller: canceller,
		metrics:   metrics,
		now:       now,
	}
}

func (u *UseCase) Execute(ctx context.Context, in model.CreatePositionInput) (position.Position, error) {
	// The database keeps microseconds, so truncate to return exactly what will be stored.
	recordedAt := in.RecordedAt.UTC().Truncate(time.Microsecond)

	// Validate before opening a transaction: invalid input must not touch the database.
	p, err := position.New(in.TripID, in.Coordinates, recordedAt, u.now())
	if err != nil {
		return position.Position{}, fmt.Errorf("new position: %w", err)
	}

	var saved position.Position

	err = u.tx.Do(ctx, func(ctx context.Context) error {
		// The row lock serializes this operation with finishing the trip.
		t, err := u.trips.GetForUpdate(ctx, p.TripID)
		if err != nil {
			return fmt.Errorf("get trip for update: %w", err)
		}

		if err := t.EnsureActive(); err != nil {
			return fmt.Errorf("check trip: %w", err)
		}

		saved, err = u.positions.Save(ctx, p)
		if err != nil {
			return fmt.Errorf("save position: %w", err)
		}

		if err := u.trips.UpdateLastPositionAt(ctx, saved.TripID, saved.RecordedAt); err != nil {
			return fmt.Errorf("update last position: %w", err)
		}

		return nil
	})
	if err != nil {
		return position.Position{}, err
	}

	// Only after a successful commit: if the transaction had rolled back, the trip would still be
	// stale in the database, and cancelling the poll before that would just lose the check for a tick.
	u.canceller.Cancel(saved.TripID)
	u.metrics.PositionSaved(ctx)

	return saved, nil
}
