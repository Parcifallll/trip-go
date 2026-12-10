//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package tripcommands

import (
	"context"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
	"github.com/Parcifallll/trip-go/internal/model"
)

type (
	useCase interface {
		Execute(ctx context.Context, in model.CreateTripCommandInput) (trip.Trip, error)
	}

	dlqPublisher interface {
		Publish(ctx context.Context, topic string, msg kafka.Message) error
	}

	metrics interface {
		CommandConsumed(ctx context.Context, result string)
	}
)

const (
	ResultOK        = "ok"
	ResultDuplicate = "duplicate"
	ResultDLQ       = "dlq"
)

const (
	ReasonInvalidMessage = "invalid_message"
	ReasonValidation     = "validation"
	ReasonDriverBusy     = "driver_busy"
	ReasonInternal       = "internal"
)
