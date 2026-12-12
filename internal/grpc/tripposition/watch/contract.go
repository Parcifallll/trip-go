//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package watch

import (
	"context"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/watch"
)

type (
	tripGetter interface {
		Execute(ctx context.Context, id uuid.UUID) (trip.Trip, error)
	}

	subscriber interface {
		Subscribe(tripID uuid.UUID) (*watch.Subscription, error)
	}
)
