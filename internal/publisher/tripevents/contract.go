//go:generate go tool mockgen -source ${GOFILE} -destination mocks_test.go -package ${GOPACKAGE}_test
package tripevents

import (
	"context"

	"github.com/Parcifallll/trip-go/internal/infra/kafka"
)

type (
	producer interface {
		Publish(ctx context.Context, topic string, msg kafka.Message) error
	}

	metrics interface {
		EventPublished(ctx context.Context, eventType, result string)
	}
)
