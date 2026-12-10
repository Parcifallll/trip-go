package tripevents_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
	"github.com/Parcifallll/trip-go/internal/publisher/tripevents"
)

const topic = "trip.events.v1"

var (
	eventID    = uuid.MustParse("9f1d2c8e-4b3a-4c1f-8e2d-77c0b5a1e934")
	tripID     = uuid.MustParse("1f0a9c62-4a1c-4f2e-9d33-2a4bb0f0b111")
	userID     = uuid.MustParse("5cb72c04-7650-45c9-a79b-bcdba0631e0c")
	driverID   = uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5")
	startedAt  = time.Date(2026, 8, 24, 12, 0, 0, 0, time.UTC)
	finishedAt = time.Date(2026, 8, 24, 12, 18, 0, 0, time.UTC)
	now        = time.Date(2026, 8, 24, 12, 18, 1, 0, time.UTC)
	errBoom    = errors.New("boom")
)

func completedTrip() trip.Trip {
	return trip.Trip{
		ID:         tripID,
		UserID:     userID,
		DriverID:   driverID,
		Price:      1450,
		Status:     trip.StatusCompleted,
		StartedAt:  startedAt,
		FinishedAt: &finishedAt,
	}
}

func newPublisher(t *testing.T) (*tripevents.Publisher, *Mockproducer, *Mockmetrics) {
	t.Helper()

	ctrl := gomock.NewController(t)
	producer := NewMockproducer(ctrl)
	metrics := NewMockmetrics(ctrl)

	p := tripevents.New(producer, metrics, topic,
		func() uuid.UUID { return eventID },
		func() time.Time { return now },
	)

	return p, producer, metrics
}

func headerValue(msg kafka.Message, key string) string {
	for _, h := range msg.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}

	return ""
}

func TestPublisher_PublishTripCompleted(t *testing.T) {
	p, producer, metrics := newPublisher(t)

	var sent kafka.Message

	producer.EXPECT().Publish(gomock.Any(), topic, gomock.Any()).DoAndReturn(
		func(_ context.Context, _ string, msg kafka.Message) error {
			sent = msg
			return nil
		})
	metrics.EXPECT().EventPublished(gomock.Any(), "trip.completed", "ok")

	if err := p.PublishTripCompleted(context.Background(), completedTrip()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if string(sent.Key) != tripID.String() {
		t.Errorf("key = %q, want trip_id %q", sent.Key, tripID)
	}

	wantHeaders := map[string]string{
		"event_type":   "trip.completed",
		"event_id":     eventID.String(),
		"content-type": "application/json",
	}
	for key, value := range wantHeaders {
		if got := headerValue(sent, key); got != value {
			t.Errorf("header %s = %q, want %q", key, got, value)
		}
	}

	var body map[string]any
	if err := json.Unmarshal(sent.Value, &body); err != nil {
		t.Fatalf("body is not JSON: %v", err)
	}

	wantBody := map[string]any{
		"event_id":    eventID.String(),
		"event_type":  "trip.completed",
		"trip_id":     tripID.String(),
		"user_id":     userID.String(),
		"driver_id":   driverID.String(),
		"price":       float64(1450),
		"started_at":  "2026-08-24T12:00:00Z",
		"finished_at": "2026-08-24T12:18:00Z",
		"occurred_at": "2026-08-24T12:18:01Z",
	}
	for key, value := range wantBody {
		if body[key] != value {
			t.Errorf("body[%s] = %v, want %v", key, body[key], value)
		}
	}
	if len(body) != len(wantBody) {
		t.Errorf("body has %d fields, want %d: %v", len(body), len(wantBody), body)
	}
	if body["event_id"] != headerValue(sent, "event_id") {
		t.Error("event_id in the header and in the body must match")
	}
}

func TestPublisher_PublishErrorIsReturnedAndCounted(t *testing.T) {
	p, producer, metrics := newPublisher(t)

	producer.EXPECT().Publish(gomock.Any(), topic, gomock.Any()).Return(errBoom)
	metrics.EXPECT().EventPublished(gomock.Any(), "trip.completed", "error")

	err := p.PublishTripCompleted(context.Background(), completedTrip())
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want %v", err, errBoom)
	}
}

func TestPublisher_TripWithoutFinishTimeIsRejected(t *testing.T) {
	p, _, _ := newPublisher(t)

	active := completedTrip()
	active.FinishedAt = nil

	if err := p.PublishTripCompleted(context.Background(), active); err == nil {
		t.Fatal("expected an error")
	}
}
