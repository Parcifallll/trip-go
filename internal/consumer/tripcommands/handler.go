package tripcommands

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
)

type Handler struct {
	uc       useCase
	dlq      dlqPublisher
	metrics  metrics
	dlqTopic string
	logger   *slog.Logger
	now      func() time.Time
}

func New(uc useCase, dlq dlqPublisher, metrics metrics, dlqTopic string, logger *slog.Logger, now func() time.Time) *Handler {
	return &Handler{uc: uc, dlq: dlq, metrics: metrics, dlqTopic: dlqTopic, logger: logger, now: now}
}

// Handle обрабатывает одно сообщение. Ошибку возвращает, только если сообщение не удалось ни
// обработать, ни отправить в DLQ: тогда оффсет не коммитится и сообщение придёт снова.
func (h *Handler) Handle(ctx context.Context, rec kafka.Record) error {
	in, err := parse(rec.Value)
	if err != nil {
		return h.sendToDLQ(ctx, rec, ReasonInvalidMessage, err)
	}

	_, err = h.uc.Execute(ctx, in)

	var validationErr *trip.ValidationError

	switch {
	case err == nil:
		h.metrics.CommandConsumed(ctx, ResultOK)
		h.logger.InfoContext(ctx, "trip command handled", slog.String("command_id", in.CommandID.String()))

		return nil
	case errors.Is(err, trip.ErrCommandAlreadyProcessed):
		h.metrics.CommandConsumed(ctx, ResultDuplicate)
		h.logger.InfoContext(ctx, "trip command is a duplicate, skipped", slog.String("command_id", in.CommandID.String()))

		return nil
	case errors.As(err, &validationErr):
		return h.sendToDLQ(ctx, rec, ReasonValidation, err)
	case errors.Is(err, trip.ErrDriverBusy):
		return h.sendToDLQ(ctx, rec, ReasonDriverBusy, err)
	default:
		return h.sendToDLQ(ctx, rec, ReasonInternal, err)
	}
}

func (h *Handler) sendToDLQ(ctx context.Context, rec kafka.Record, reason string, cause error) error {
	headers := make([]kafka.Header, 0, len(rec.Headers)+6)
	headers = append(headers, rec.Headers...)
	headers = append(headers,
		kafka.Header{Key: "dlq.reason", Value: []byte(reason)},
		kafka.Header{Key: "dlq.error", Value: []byte(cause.Error())},
		kafka.Header{Key: "dlq.original_topic", Value: []byte(rec.Topic)},
		kafka.Header{Key: "dlq.original_partition", Value: []byte(strconv.Itoa(int(rec.Partition)))},
		kafka.Header{Key: "dlq.original_offset", Value: []byte(strconv.FormatInt(rec.Offset, 10))},
		kafka.Header{Key: "dlq.occurred_at", Value: []byte(h.now().UTC().Format(time.RFC3339))},
	)

	err := h.dlq.Publish(ctx, h.dlqTopic, kafka.Message{Key: rec.Key, Value: rec.Value, Headers: headers})
	if err != nil {
		return fmt.Errorf("publish to dlq: %w", err)
	}

	h.metrics.CommandConsumed(ctx, ResultDLQ)
	h.logger.ErrorContext(ctx, "trip command sent to dlq",
		slog.String("reason", reason),
		slog.String("topic", rec.Topic),
		slog.Int("partition", int(rec.Partition)),
		slog.Int64("offset", rec.Offset),
		slog.Any("error", cause),
	)

	return nil
}
