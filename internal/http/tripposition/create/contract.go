//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package create

import (
	"context"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/model"
)

type useCase interface {
	Execute(ctx context.Context, in model.CreatePositionInput) (position.Position, error)
}
