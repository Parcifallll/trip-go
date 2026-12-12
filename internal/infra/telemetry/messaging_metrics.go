package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type MessagingMetrics struct {
	publishDuration metric.Float64Histogram
	eventsPublished metric.Int64Counter
	commandsConsume metric.Int64Counter
	meter           metric.Meter
}

func NewMessagingMetrics(mp metric.MeterProvider) (*MessagingMetrics, error) {
	meter := mp.Meter(instrumentationName)

	publishDuration, err := meter.Float64Histogram(
		"messaging.publish.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of publishing a message to a topic."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5),
	)
	if err != nil {
		return nil, fmt.Errorf("create messaging.publish.duration histogram: %w", err)
	}

	eventsPublished, err := meter.Int64Counter(
		"tripgo.events.published",
		metric.WithUnit("{event}"),
		metric.WithDescription("Published events. result=error means the event is lost."),
	)
	if err != nil {
		return nil, fmt.Errorf("create events.published counter: %w", err)
	}

	commandsConsumed, err := meter.Int64Counter(
		"tripgo.commands.consumed",
		metric.WithUnit("{command}"),
		metric.WithDescription("How the handling of a command ended: ok, duplicate or dlq."),
	)
	if err != nil {
		return nil, fmt.Errorf("create commands.consumed counter: %w", err)
	}

	return &MessagingMetrics{
		publishDuration: publishDuration,
		eventsPublished: eventsPublished,
		commandsConsume: commandsConsumed,
		meter:           meter,
	}, nil
}

func (m *MessagingMetrics) PublishDuration(ctx context.Context, topic string, d time.Duration) {
	m.publishDuration.Record(ctx, d.Seconds(), metric.WithAttributes(
		attribute.String("messaging.destination.name", topic),
	))
}

func (m *MessagingMetrics) EventPublished(ctx context.Context, eventType, result string) {
	m.eventsPublished.Add(ctx, 1, metric.WithAttributes(
		attribute.String("event_type", eventType),
		attribute.String(resultKey, result),
	))
}

func (m *MessagingMetrics) CommandConsumed(ctx context.Context, result string) {
	m.commandsConsume.Add(ctx, 1, metric.WithAttributes(attribute.String(resultKey, result)))
}

func (m *MessagingMetrics) ObserveLag(lag func() int64) error {
	gauge, err := m.meter.Int64ObservableGauge(
		"tripgo.consumer.lag",
		metric.WithUnit("{message}"),
		metric.WithDescription("How many messages of the subscribed topics are not read yet."),
	)
	if err != nil {
		return fmt.Errorf("create consumer.lag gauge: %w", err)
	}

	_, err = m.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(gauge, lag())

		return nil
	}, gauge)
	if err != nil {
		return fmt.Errorf("register consumer.lag callback: %w", err)
	}

	return nil
}
