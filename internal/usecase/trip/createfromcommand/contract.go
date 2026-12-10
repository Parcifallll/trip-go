//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package createfromcommand

import (
	"context"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/model"
)

type (
	tripCreator interface {
		Execute(ctx context.Context, in model.CreateTripInput) (trip.Trip, error)
	}

	commandRepository interface {
		Exists(ctx context.Context, commandID uuid.UUID) (bool, error)
		Save(ctx context.Context, commandID, tripID uuid.UUID) error
	}

	txManager interface {
		Do(ctx context.Context, fn func(ctx context.Context) error) error
	}
)
