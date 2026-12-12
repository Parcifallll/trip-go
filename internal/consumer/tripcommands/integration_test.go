//go:build integration

package tripcommands_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/Parcifallll/trip-go/internal/config"
	"github.com/Parcifallll/trip-go/internal/consumer/tripcommands"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
	"github.com/Parcifallll/trip-go/internal/infra/postgres"
	"github.com/Parcifallll/trip-go/internal/infra/postgres/transaction"
	commandrepo "github.com/Parcifallll/trip-go/internal/repository/command"
	triprepo "github.com/Parcifallll/trip-go/internal/repository/trip"
	createusecase "github.com/Parcifallll/trip-go/internal/usecase/trip/create"
	createfromcommand "github.com/Parcifallll/trip-go/internal/usecase/trip/createfromcommand"
)

type noopMetrics struct{}

func (noopMetrics) TripCreated(context.Context)                            {}
func (noopMetrics) CommandConsumed(context.Context, string)                {}
func (noopMetrics) PublishDuration(context.Context, string, time.Duration) {}

type integrationEnv struct {
	cfg      *config.Config
	pool     *pgxpool.Pool
	producer *kafka.Producer
}

// newIntegrationEnv поднимает настоящий consumer группы с уникальным именем, чтобы тест
// не мешал сервису и не разбирал старые сообщения.
func newIntegrationEnv(t *testing.T) *integrationEnv {
	t.Helper()

	t.Chdir("../../..")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("load config: %v", err)
	}

	pool, err := postgres.NewPool(context.Background(), postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	}, nil)
	if err != nil {
		t.Fatalf("connect to database: %v", err)
	}
	t.Cleanup(pool.Close)

	tracer := noop.NewTracerProvider().Tracer("test")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	producer, err := kafka.NewProducer(kafka.ProducerConfig{
		Brokers:        cfg.BrokerBrokers,
		PublishTimeout: 5 * time.Second,
	}, tracer, noopMetrics{})
	if err != nil {
		t.Fatalf("create producer: %v", err)
	}
	t.Cleanup(producer.Close)

	tx := transaction.NewManager(pool, cfg.DatabaseRollbackTimeout)
	trips := triprepo.New(pool, cfg.DatabaseQueryTimeout)
	history := triprepo.NewHistory(pool, cfg.DatabaseQueryTimeout)

	createUC := createusecase.New(trips, history, tx, noopMetrics{}, logger, time.Now, uuid.New)
	useCase := createfromcommand.New(createUC, commandrepo.New(pool, cfg.DatabaseQueryTimeout), tx)
	handler := tripcommands.New(useCase, producer, noopMetrics{}, cfg.TripCommandsDLQTopic, logger, time.Now)

	consumer, err := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:       cfg.BrokerBrokers,
		Group:         "it-" + uuid.NewString(),
		Topics:        []string{cfg.TripCommandsTopic},
		HandleTimeout: 10 * time.Second,
		StartFromEnd:  true,
	}, handler, tracer, logger)
	if err != nil {
		t.Fatalf("create consumer: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	go func() {
		defer close(done)
		_ = consumer.Run(ctx)
	}()

	t.Cleanup(func() {
		cancel()
		<-done
		consumer.Close()
	})

	return &integrationEnv{cfg: cfg, pool: pool, producer: producer}
}

func (e *integrationEnv) publishCommand(t *testing.T, key, value string) {
	t.Helper()

	err := e.producer.Publish(context.Background(), e.cfg.TripCommandsTopic, kafka.Message{
		Key:     []byte(key),
		Value:   []byte(value),
		Headers: []kafka.Header{{Key: "content-type", Value: []byte("application/json")}},
	})
	if err != nil {
		t.Fatalf("publish command: %v", err)
	}
}

func (e *integrationEnv) countTrips(t *testing.T, driverID uuid.UUID) int {
	t.Helper()

	var n int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM trips WHERE driver_id = $1`, driverID).Scan(&n); err != nil {
		t.Fatalf("count trips: %v", err)
	}

	return n
}

func commandJSON(commandID, driverID uuid.UUID) string {
	return fmt.Sprintf(`{
  "command_id": %q,
  "user_id": %q,
  "driver_id": %q,
  "start_point": {"latitude": 59.9398, "longitude": 30.3146},
  "end_point": {"latitude": 59.9290, "longitude": 30.3626},
  "price": 1450,
  "issued_at": "2026-12-11T12:00:00Z"
}`, commandID, uuid.New(), driverID)
}

// Команда повторяется намеренно: consumer-группа присоединяется не мгновенно, а повторы
// заодно проверяют идемпотентность: поездка должна появиться ровно одна.
func TestIntegration_CommandCreatesExactlyOneTrip(t *testing.T) {
	e := newIntegrationEnv(t)

	commandID, driverID := uuid.New(), uuid.New()
	body := commandJSON(commandID, driverID)

	deadline := time.Now().Add(30 * time.Second)
	for e.countTrips(t, driverID) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the trip was not created from the command in time")
		}

		e.publishCommand(t, driverID.String(), body)
		time.Sleep(500 * time.Millisecond)
	}

	e.publishCommand(t, driverID.String(), body)
	time.Sleep(2 * time.Second)

	if got := e.countTrips(t, driverID); got != 1 {
		t.Errorf("got %d trips for the driver, want exactly 1", got)
	}

	var processed int
	if err := e.pool.QueryRow(context.Background(),
		`SELECT count(*) FROM processed_commands WHERE command_id = $1`, commandID).Scan(&processed); err != nil {
		t.Fatalf("count processed commands: %v", err)
	}
	if processed != 1 {
		t.Errorf("got %d processed_commands rows, want 1", processed)
	}
}

func TestIntegration_BrokenMessageGoesToDLQ(t *testing.T) {
	e := newIntegrationEnv(t)

	marker := "broken-" + uuid.NewString()
	body := fmt.Sprintf(`{"command_id": %q, `, marker)

	dlq, err := kgo.NewClient(
		kgo.SeedBrokers(e.cfg.BrokerBrokers...),
		kgo.ConsumeTopics(e.cfg.TripCommandsDLQTopic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd()),
	)
	if err != nil {
		t.Fatalf("create dlq client: %v", err)
	}
	t.Cleanup(dlq.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for ctx.Err() == nil {
		e.publishCommand(t, marker, body)

		pollCtx, pollCancel := context.WithTimeout(ctx, time.Second)
		fetches := dlq.PollFetches(pollCtx)
		pollCancel()

		var found *kgo.Record

		fetches.EachRecord(func(r *kgo.Record) {
			if bytes.Contains(r.Value, []byte(marker)) {
				found = r
			}
		})

		if found == nil {
			continue
		}

		headers := map[string]string{}
		for _, h := range found.Headers {
			headers[h.Key] = string(h.Value)
		}

		if headers["dlq.reason"] != tripcommands.ReasonInvalidMessage {
			t.Errorf("dlq.reason = %q, want %q", headers["dlq.reason"], tripcommands.ReasonInvalidMessage)
		}
		for _, key := range []string{"dlq.error", "dlq.original_topic", "dlq.original_partition", "dlq.original_offset", "dlq.occurred_at"} {
			if headers[key] == "" {
				t.Errorf("header %s is empty", key)
			}
		}

		return
	}

	t.Fatal("the broken message did not reach the DLQ in time")
}
