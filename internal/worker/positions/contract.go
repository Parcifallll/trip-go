//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package positions

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/model"
)

const (
	ResultQueued    = "queued"
	ResultDuplicate = "duplicate"
	ResultDropped   = "dropped"
)

const (
	OutcomeSuccess   = "success"
	OutcomeError     = "error"
	OutcomeCancelled = "cancelled"
)

type (
	staleTripFinder interface {
		ListStale(ctx context.Context, staleAfter time.Duration) ([]model.StaleTrip, error)
	}

	pusher interface {
		RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error
	}

	metrics interface {
		StaleCheck(ctx context.Context, result string)
		PositionRequest(ctx context.Context, result string)
		PositionRequestDuration(ctx context.Context, result string, d time.Duration)
	}
)

type Ticker interface {
	C() <-chan time.Time
	Stop()
}

type TickerFactory func(d time.Duration) Ticker
