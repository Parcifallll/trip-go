package tripcommands_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/consumer/tripcommands"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
	"github.com/Parcifallll/trip-go/internal/model"
)

const (
	dlqTopic = "trip.commands.v1.dlq"
	validCmd = `{
  "command_id": "3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73",
  "user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c",
  "driver_id": "8860b315-ec86-42eb-a17c-7c163d721ff5",
  "start_point": {"latitude": 59.9398, "longitude": 30.3146},
  "end_point": {"latitude": 59.9290, "longitude": 30.3626},
  "price": 1450,
  "issued_at": "2026-08-24T12:00:00Z"
}`
)

var (
	now     = time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	errBoom = errors.New("boom")
)

type fixture struct {
	uc      *MockuseCase
	dlq     *MockdlqPublisher
	metrics *Mockmetrics
	handler *tripcommands.Handler
}

func newFixture(t *testing.T) *fixture {
	t.Helper()

	ctrl := gomock.NewController(t)
	f := &fixture{
		uc:      NewMockuseCase(ctrl),
		dlq:     NewMockdlqPublisher(ctrl),
		metrics: NewMockmetrics(ctrl),
	}
	f.handler = tripcommands.New(
		f.uc, f.dlq, f.metrics, dlqTopic,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		func() time.Time { return now },
	)

	return f
}

func record(value string) kafka.Record {
	return kafka.Record{
		Topic:     "trip.commands.v1",
		Partition: 2,
		Offset:    41,
		Key:       []byte("8860b315-ec86-42eb-a17c-7c163d721ff5"),
		Value:     []byte(value),
		Headers:   []kafka.Header{{Key: "content-type", Value: []byte("application/json")}},
	}
}

func header(msg kafka.Message, key string) string {
	for _, h := range msg.Headers {
		if h.Key == key {
			return string(h.Value)
		}
	}

	return ""
}

func TestHandler_ValidCommandCreatesTrip(t *testing.T) {
	f := newFixture(t)

	f.uc.EXPECT().Execute(gomock.Any(), gomock.Any()).DoAndReturn(
		func(_ context.Context, in model.CreateTripCommandInput) (trip.Trip, error) {
			if in.CommandID != uuid.MustParse("3a7c1e55-2f90-4b6d-9a11-6d4e0f2b8c73") {
				t.Errorf("command id = %s", in.CommandID)
			}
			if in.Trip.DriverID != uuid.MustParse("8860b315-ec86-42eb-a17c-7c163d721ff5") || in.Trip.Price != 1450 {
				t.Errorf("trip input = %+v", in.Trip)
			}
			if in.Trip.StartPoint != (trip.Coordinates{Latitude: 59.9398, Longitude: 30.3146}) {
				t.Errorf("start point = %+v", in.Trip.StartPoint)
			}

			return trip.Trip{}, nil
		})
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultOK)

	if err := f.handler.Handle(context.Background(), record(validCmd)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestHandler_DuplicateIsSkippedAndNotSentToDLQ(t *testing.T) {
	f := newFixture(t)

	f.uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{}, trip.ErrCommandAlreadyProcessed)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDuplicate)

	if err := f.handler.Handle(context.Background(), record(validCmd)); err != nil {
		t.Fatalf("a duplicate must be committed without an error, got: %v", err)
	}
}

func TestHandler_UnprocessableMessagesGoToDLQ(t *testing.T) {
	tests := []struct {
		name       string
		value      string
		ucErr      error
		callsUC    bool
		wantReason string
	}{
		{"broken json", `{"command_id": `, nil, false, tripcommands.ReasonInvalidMessage},
		{"not json at all", `hello`, nil, false, tripcommands.ReasonInvalidMessage},
		{"command id is not a uuid", `{"command_id": "42"}`, nil, false, tripcommands.ReasonInvalidMessage},
		{"no command id", `{"user_id": "5cb72c04-7650-45c9-a79b-bcdba0631e0c"}`, nil, false, tripcommands.ReasonInvalidMessage},
		{"validation failed", validCmd, &trip.ValidationError{Field: "price", Reason: "must not be negative"}, true, tripcommands.ReasonValidation},
		{"driver busy", validCmd, trip.ErrDriverBusy, true, tripcommands.ReasonDriverBusy},
		{"internal error", validCmd, errBoom, true, tripcommands.ReasonInternal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)

			if tt.callsUC {
				f.uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{}, tt.ucErr)
			}

			var sent kafka.Message

			f.dlq.EXPECT().Publish(gomock.Any(), dlqTopic, gomock.Any()).DoAndReturn(
				func(_ context.Context, _ string, msg kafka.Message) error {
					sent = msg
					return nil
				})
			f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)

			if err := f.handler.Handle(context.Background(), record(tt.value)); err != nil {
				t.Fatalf("a message sent to DLQ must be committed without an error, got: %v", err)
			}

			if string(sent.Value) != tt.value {
				t.Errorf("value = %q, want the original message", sent.Value)
			}
			if string(sent.Key) != "8860b315-ec86-42eb-a17c-7c163d721ff5" {
				t.Errorf("key = %q, want the original key", sent.Key)
			}

			want := map[string]string{
				"dlq.reason":             tt.wantReason,
				"dlq.original_topic":     "trip.commands.v1",
				"dlq.original_partition": "2",
				"dlq.original_offset":    "41",
				"dlq.occurred_at":        "2026-12-11T12:00:00Z",
				"content-type":           "application/json",
			}
			for key, value := range want {
				if got := header(sent, key); got != value {
					t.Errorf("header %s = %q, want %q", key, got, value)
				}
			}
			if header(sent, "dlq.error") == "" {
				t.Error("header dlq.error must describe the failure")
			}
		})
	}
}

func TestHandler_BadMessageDoesNotBlockTheNextOne(t *testing.T) {
	f := newFixture(t)

	f.dlq.EXPECT().Publish(gomock.Any(), dlqTopic, gomock.Any()).Return(nil)
	f.uc.EXPECT().Execute(gomock.Any(), gomock.Any()).Return(trip.Trip{}, nil)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultDLQ)
	f.metrics.EXPECT().CommandConsumed(gomock.Any(), tripcommands.ResultOK)

	if err := f.handler.Handle(context.Background(), record(`{broken`)); err != nil {
		t.Fatalf("bad message: %v", err)
	}
	if err := f.handler.Handle(context.Background(), record(validCmd)); err != nil {
		t.Fatalf("next message: %v", err)
	}
}

func TestHandler_DLQFailureIsReturnedSoTheMessageIsRedelivered(t *testing.T) {
	f := newFixture(t)

	f.dlq.EXPECT().Publish(gomock.Any(), dlqTopic, gomock.Any()).Return(errBoom)

	err := f.handler.Handle(context.Background(), record(`{broken`))
	if !errors.Is(err, errBoom) {
		t.Fatalf("error = %v, want %v", err, errBoom)
	}
}
