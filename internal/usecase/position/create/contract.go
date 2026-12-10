//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package create

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
)

type (
	tripRepository interface {
		GetForUpdate(ctx context.Context, id uuid.UUID) (trip.Trip, error)
		UpdateLastPositionAt(ctx context.Context, id uuid.UUID, at time.Time) error
	}

	positionRepository interface {
		Save(ctx context.Context, p position.Position) (position.Position, error)
	}

	txManager interface {
		Do(ctx context.Context, fn func(ctx context.Context) error) error
	}

	staleCheckCanceller interface {
		Cancel(tripID uuid.UUID)
	}

	positionBroadcaster interface {
		Publish(p position.Position)
	}

	metrics interface {
		PositionSaved(ctx context.Context)
	}
)
