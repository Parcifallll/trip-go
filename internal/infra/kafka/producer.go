package kafka

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type ProducerConfig struct {
	Brokers        []string
	PublishTimeout time.Duration
}

type Producer struct {
	client     *kgo.Client
	tracer     trace.Tracer
	metrics    publishMetrics
	propagator propagation.TextMapPropagator
	timeout    time.Duration
}

func NewProducer(cfg ProducerConfig, tracer trace.Tracer, metrics publishMetrics) (*Producer, error) {
	if len(cfg.Brokers) == 0 {
		return nil, errors.New("kafka producer: brokers are required")
	}
	if cfg.PublishTimeout <= 0 {
		return nil, errors.New("kafka producer: publish timeout must be positive")
	}

	client, err := kgo.NewClient(
		kgo.SeedBrokers(cfg.Brokers...),
		kgo.ClientID("trip-service-producer"),
		kgo.ProduceRequestTimeout(cfg.PublishTimeout),
		kgo.RecordDeliveryTimeout(cfg.PublishTimeout),
	)
	if err != nil {
		return nil, fmt.Errorf("create kafka producer client: %w", err)
	}

	return &Producer{
		client:     client,
		tracer:     tracer,
		metrics:    metrics,
		propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
		timeout:    cfg.PublishTimeout,
	}, nil
}

func (p *Producer) Publish(ctx context.Context, topic string, msg Message) error {
	ctx, span := p.tracer.Start(ctx, "publish "+topic,
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", topic),
		),
	)
	defer span.End()

	headers := append([]Header(nil), msg.Headers...)
	p.propagator.Inject(ctx, headerCarrier{headers: &headers})

	rec := &kgo.Record{
		Topic:   topic,
		Key:     msg.Key,
		Value:   msg.Value,
		Headers: toKgoHeaders(headers),
	}

	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()

	start := time.Now()
	err := p.client.ProduceSync(ctx, rec).FirstErr()
	p.metrics.PublishDuration(ctx, topic, time.Since(start))

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")

		return fmt.Errorf("publish to %s: %w", topic, err)
	}

	return nil
}

func (p *Producer) Close() {
	p.client.Close()
}
