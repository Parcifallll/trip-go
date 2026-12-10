package finish

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
)

const reasonFinished = "trip finished by driver"

type UseCase struct {
	trips   tripRepository
	history historyRepository
	tx      txManager
	metrics metrics
	events  eventPublisher
	streams streamCloser
	logger  *slog.Logger
	now     func() time.Time
}

func New(
	trips tripRepository,
	history historyRepository,
	tx txManager,
	metrics metrics,
	events eventPublisher,
	streams streamCloser,
	logger *slog.Logger,
	now func() time.Time,
) *UseCase {
	return &UseCase{
		trips:   trips,
		history: history,
		tx:      tx,
		metrics: metrics,
		events:  events,
		streams: streams,
		logger:  logger,
		now:     now,
	}
}

func (u *UseCase) Execute(ctx context.Context, id uuid.UUID) (trip.Trip, error) {
	var result trip.Trip

	err := u.tx.Do(ctx, func(ctx context.Context) error {
		t, err := u.trips.GetForUpdate(ctx, id)
		if err != nil {
			return fmt.Errorf("get trip for update: %w", err)
		}

		from := t.Status
		if err := t.Finish(u.now().UTC().Truncate(time.Microsecond)); err != nil {
			return fmt.Errorf("finish trip: %w", err)
		}

		if err := u.trips.Update(ctx, t); err != nil {
			return fmt.Errorf("update trip: %w", err)
		}

		change := model.StatusChange{TripID: t.ID, From: &from, To: t.Status, Reason: reasonFinished}
		if err := u.history.Add(ctx, change); err != nil {
			return fmt.Errorf("add status history: %w", err)
		}

		result = t
		return nil
	})
	if err != nil {
		return trip.Trip{}, err
	}

	u.metrics.TripCompleted(ctx)
	u.logger.InfoContext(ctx, "trip completed", slog.String("trip_id", result.ID.String()))

	// Открытые потоки координат этой поездки закрываются: передавать больше нечего.
	u.streams.TripFinished(result.ID)

	// Поездка уже завершена и закоммичена: если событие не ушло, откатывать нечего,
	// оно просто теряется (его закрывает transactional outbox в ЛР5).
	if err := u.events.PublishTripCompleted(context.WithoutCancel(ctx), result); err != nil {
		u.logger.ErrorContext(ctx, "trip completed event lost",
			slog.String("trip_id", result.ID.String()),
			slog.Any("error", err),
		)
	}

	return result, nil
}
