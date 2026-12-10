package tripevents

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
)

const (
	EventTypeTripCompleted = "trip.completed"
	contentTypeJSON        = "application/json"
)

type tripCompletedEvent struct {
	EventID    uuid.UUID `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     uuid.UUID `json:"trip_id"`
	UserID     uuid.UUID `json:"user_id"`
	DriverID   uuid.UUID `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type Publisher struct {
	producer producer
	metrics  metrics
	topic    string
	newID    func() uuid.UUID
	now      func() time.Time
}

func New(producer producer, metrics metrics, topic string, newID func() uuid.UUID, now func() time.Time) *Publisher {
	return &Publisher{producer: producer, metrics: metrics, topic: topic, newID: newID, now: now}
}

// PublishTripCompleted публикует событие о завершённой поездке. Ключ сообщения trip_id,
// event_id в заголовке и в теле один и тот же.
func (p *Publisher) PublishTripCompleted(ctx context.Context, t trip.Trip) error {
	if t.FinishedAt == nil {
		return fmt.Errorf("trip %s has no finished_at", t.ID)
	}

	eventID := p.newID()

	body, err := json.Marshal(tripCompletedEvent{
		EventID:    eventID,
		EventType:  EventTypeTripCompleted,
		TripID:     t.ID,
		UserID:     t.UserID,
		DriverID:   t.DriverID,
		Price:      t.Price,
		StartedAt:  t.StartedAt.UTC(),
		FinishedAt: t.FinishedAt.UTC(),
		OccurredAt: p.now().UTC(),
	})
	if err != nil {
		p.metrics.EventPublished(ctx, EventTypeTripCompleted, "error")
		return fmt.Errorf("marshal trip completed event: %w", err)
	}

	err = p.producer.Publish(ctx, p.topic, kafka.Message{
		Key:   []byte(t.ID.String()),
		Value: body,
		Headers: []kafka.Header{
			{Key: "event_type", Value: []byte(EventTypeTripCompleted)},
			{Key: "event_id", Value: []byte(eventID.String())},
			{Key: "content-type", Value: []byte(contentTypeJSON)},
		},
	})
	if err != nil {
		p.metrics.EventPublished(ctx, EventTypeTripCompleted, "error")
		return fmt.Errorf("publish trip completed event: %w", err)
	}

	p.metrics.EventPublished(ctx, EventTypeTripCompleted, "ok")

	return nil
}
