//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package list

import (
	"context"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/position"
)

type useCase interface {
	Execute(ctx context.Context, tripID uuid.UUID) ([]position.Position, error)
}
