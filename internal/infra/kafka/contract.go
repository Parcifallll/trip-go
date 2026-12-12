package kafka

import (
	"context"
	"time"
)

type publishMetrics interface {
	PublishDuration(ctx context.Context, topic string, d time.Duration)
}

type Handler interface {
	Handle(ctx context.Context, rec Record) error
}
