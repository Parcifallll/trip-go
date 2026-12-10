package kafka

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	commitTimeout = 10 * time.Second
	retryPause    = time.Second
)

type ConsumerConfig struct {
	Brokers       []string
	Group         string
	Topics        []string
	HandleTimeout time.Duration
	// StartFromEnd включает чтение только новых сообщений для группы без сохранённых оффсетов.
	// По умолчанию новая группа читает топик с начала, чтобы не пропустить команды.
	StartFromEnd bool
}

type Consumer struct {
	client        *kgo.Client
	handler       Handler
	tracer        trace.Tracer
	logger        *slog.Logger
	propagator    propagation.TextMapPropagator
	handleTimeout time.Duration
	group         string

	mu  sync.Mutex
	lag map[string]int64

	closed atomic.Bool
}

func NewConsumer(cfg ConsumerConfig, handler Handler, tracer trace.Tracer, logger *slog.Logger) (*Consumer, error) {
	switch {
	case len(cfg.Brokers) == 0:
		return nil, errors.New("kafka consumer: brokers are required")
	case cfg.Group == "":
		return nil, errors.New("kafka consumer: group is required")
	case len(cfg.Topics) == 0:
		return nil, errors.New("kafka consumer: topics are required")
	case cfg.HandleTimeout <= 0:
		return nil, errors.New("kafka consumer: handle timeout must be positive")
	}

	opts := []kgo.Opt{
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.ClientID("trip-service-consumer"),
		kgo.ConsumerGroup(cfg.Group),
		kgo.ConsumeTopics(cfg.Topics...),
		kgo.DisableAutoCommit(),
		kgo.BlockRebalanceOnPoll(),
	}
	if cfg.StartFromEnd {
		opts = append(opts, kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd()))
	}

	client, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, fmt.Errorf("create kafka consumer client: %w", err)
	}

	return &Consumer{
		client:        client,
		handler:       handler,
		tracer:        tracer,
		logger:        logger,
		propagator:    propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
		handleTimeout: cfg.HandleTimeout,
		group:         cfg.Group,
		lag:           make(map[string]int64),
	}, nil
}

// Run читает топики, пока не отменён ctx. Партиции из одной выборки обрабатываются
// параллельно, записи внутри партиции строго по порядку. Оффсет коммитится вручную
// и только после обработки записи.
func (c *Consumer) Run(ctx context.Context) error {
	for {
		fetches := c.client.PollFetches(ctx)
		if fetches.IsClientClosed() || ctx.Err() != nil {
			return nil
		}

		for _, fe := range fetches.Errors() {
			c.logger.ErrorContext(ctx, "kafka fetch failed",
				slog.String("topic", fe.Topic),
				slog.Int("partition", int(fe.Partition)),
				slog.Any("error", fe.Err),
			)
		}

		failed := c.processFetches(ctx, fetches)
		c.client.AllowRebalance()

		if failed {
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(retryPause):
			}
		}
	}
}

type partitionBatch struct {
	topic         string
	partition     int32
	highWatermark int64
	records       []*kgo.Record
}

func (c *Consumer) processFetches(ctx context.Context, fetches kgo.Fetches) bool {
	var batches []partitionBatch

	fetches.EachPartition(func(p kgo.FetchTopicPartition) {
		if len(p.Records) == 0 {
			return
		}

		batches = append(batches, partitionBatch{
			topic:         p.Topic,
			partition:     p.Partition,
			highWatermark: p.HighWatermark,
			records:       p.Records,
		})
	})

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		toCommit []*kgo.Record
		failed   atomic.Bool
	)

	for _, b := range batches {
		wg.Add(1)

		go func() {
			defer wg.Done()

			last, ok := c.processPartition(ctx, b)
			if !ok {
				failed.Store(true)
			}

			if last != nil {
				mu.Lock()
				toCommit = append(toCommit, last)
				mu.Unlock()
			}
		}()
	}

	wg.Wait()

	if len(toCommit) > 0 {
		commitCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), commitTimeout)
		defer cancel()

		if err := c.client.CommitRecords(commitCtx, toCommit...); err != nil {
			c.logger.ErrorContext(ctx, "kafka commit failed", slog.Any("error", err))
			failed.Store(true)
		}
	}

	return failed.Load()
}

func (c *Consumer) processPartition(ctx context.Context, b partitionBatch) (*kgo.Record, bool) {
	var last *kgo.Record

	for _, rec := range b.records {
		if ctx.Err() != nil {
			break
		}

		if err := c.handleRecord(ctx, rec); err != nil {
			c.logger.ErrorContext(ctx, "kafka record handling failed, it will be redelivered",
				slog.String("topic", rec.Topic),
				slog.Int("partition", int(rec.Partition)),
				slog.Int64("offset", rec.Offset),
				slog.Any("error", err),
			)
			c.rewind(rec)
			c.setLag(b, last)

			return last, false
		}

		last = rec
	}

	c.setLag(b, last)

	return last, true
}

func (c *Consumer) handleRecord(ctx context.Context, rec *kgo.Record) (err error) {
	hctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.handleTimeout)
	defer cancel()

	headers := fromKgoHeaders(rec.Headers)
	hctx = c.propagator.Extract(hctx, headerCarrier{headers: &headers})

	hctx, span := c.tracer.Start(hctx, "consume "+rec.Topic,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", rec.Topic),
			attribute.String("messaging.kafka.consumer.group", c.group),
			attribute.String("messaging.kafka.partition", strconv.Itoa(int(rec.Partition))),
			attribute.Int64("messaging.kafka.offset", rec.Offset),
		),
	)
	defer span.End()

	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic in handler: %v\n%s", p, debug.Stack())
		}

		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, "handling failed")
		}
	}()

	return c.handler.Handle(hctx, Record{
		Topic:     rec.Topic,
		Partition: rec.Partition,
		Offset:    rec.Offset,
		Key:       rec.Key,
		Value:     rec.Value,
		Headers:   headers,
		Timestamp: rec.Timestamp,
	})
}

func (c *Consumer) rewind(rec *kgo.Record) {
	c.client.SetOffsets(map[string]map[int32]kgo.EpochOffset{
		rec.Topic: {rec.Partition: {Epoch: -1, Offset: rec.Offset}},
	})
}

func (c *Consumer) setLag(b partitionBatch, last *kgo.Record) {
	next := b.records[0].Offset
	if last != nil {
		next = last.Offset + 1
	}

	lag := b.highWatermark - next
	if lag < 0 {
		lag = 0
	}

	c.mu.Lock()
	c.lag[b.topic+"/"+strconv.Itoa(int(b.partition))] = lag
	c.mu.Unlock()
}

// Lag возвращает сумму отставания по партициям, которые консьюмер читал в последних выборках.
func (c *Consumer) Lag() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()

	var total int64
	for _, v := range c.lag {
		total += v
	}

	return total
}

func (c *Consumer) Close() {
	if c.closed.CompareAndSwap(false, true) {
		c.client.CloseAllowingRebalance()
	}
}
