package position

import (
	"context"
	"time"

	"github.com/Masterminds/squirrel"

	"github.com/Parcifallll/trip-go/internal/infra/postgres/transaction"
)

const (
	positionsTable = "trip_positions"

	colID         = "id"
	colTripID     = "trip_id"
	colLatitude   = "latitude"
	colLongitude  = "longitude"
	colRecordedAt = "recorded_at"
)

type Repository struct {
	pool    executor
	sb      squirrel.StatementBuilderType
	timeout time.Duration
}

func New(pool executor, queryTimeout time.Duration) *Repository {
	return &Repository{
		pool:    pool,
		sb:      squirrel.StatementBuilder.PlaceholderFormat(squirrel.Dollar),
		timeout: queryTimeout,
	}
}

func (r *Repository) executor(ctx context.Context) executor {
	if tx := transaction.GetTx(ctx); tx != nil {
		return tx
	}
	return r.pool
}
