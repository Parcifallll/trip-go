package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

const resultKey = "result"

type PositionMetrics struct {
	meter           metric.Meter
	saved           metric.Int64Counter
	staleChecks     metric.Int64Counter
	requests        metric.Int64Counter
	requestDuration metric.Float64Histogram
}

func NewPositionMetrics(mp metric.MeterProvider) (*PositionMetrics, error) {
	meter := mp.Meter(instrumentationName)

	saved, err := meter.Int64Counter(
		"tripgo.positions.saved",
		metric.WithUnit("{position}"),
		metric.WithDescription("Number of saved positions."),
	)
	if err != nil {
		return nil, fmt.Errorf("create positions.saved counter: %w", err)
	}

	staleChecks, err := meter.Int64Counter(
		"tripgo.stale_checks",
		metric.WithUnit("{check}"),
		metric.WithDescription("What the scanner did with a stale trip on a tick: queued, duplicate or dropped."),
	)
	if err != nil {
		return nil, fmt.Errorf("create stale_checks counter: %w", err)
	}

	requests, err := meter.Int64Counter(
		"tripgo.position_requests",
		metric.WithUnit("{request}"),
		metric.WithDescription("How an attempt to request a position ended: success, error or cancelled."),
	)
	if err != nil {
		return nil, fmt.Errorf("create position_requests counter: %w", err)
	}

	requestDuration, err := meter.Float64Histogram(
		"tripgo.position_requests.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of a Push Service call."),
		metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5),
	)
	if err != nil {
		return nil, fmt.Errorf("create position_requests.duration histogram: %w", err)
	}

	return &PositionMetrics{
		meter:           meter,
		saved:           saved,
		staleChecks:     staleChecks,
		requests:        requests,
		requestDuration: requestDuration,
	}, nil
}

func (m *PositionMetrics) PositionSaved(ctx context.Context) {
	m.saved.Add(ctx, 1)
}

func (m *PositionMetrics) StaleCheck(ctx context.Context, result string) {
	m.staleChecks.Add(ctx, 1, metric.WithAttributes(attribute.String(resultKey, result)))
}

func (m *PositionMetrics) PositionRequest(ctx context.Context, result string) {
	m.requests.Add(ctx, 1, metric.WithAttributes(attribute.String(resultKey, result)))
}

func (m *PositionMetrics) PositionRequestDuration(ctx context.Context, result string, d time.Duration) {
	m.requestDuration.Record(ctx, d.Seconds(), metric.WithAttributes(attribute.String(resultKey, result)))
}

func (m *PositionMetrics) ObservePool(queueSize, activeWorkers func() int) error {
	_, err := m.meter.Int64ObservableGauge(
		"tripgo.position_requests.queue.size",
		metric.WithUnit("{task}"),
		metric.WithDescription("Number of tasks waiting in the queue."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(queueSize()))
			return nil
		}),
	)
	if err != nil {
		return fmt.Errorf("create position_requests.queue.size gauge: %w", err)
	}

	_, err = m.meter.Int64ObservableGauge(
		"tripgo.position_requests.workers.active",
		metric.WithUnit("{worker}"),
		metric.WithDescription("Number of workers busy with a request."),
		metric.WithInt64Callback(func(_ context.Context, o metric.Int64Observer) error {
			o.Observe(int64(activeWorkers()))
			return nil
		}),
	)
	if err != nil {
		return fmt.Errorf("create position_requests.workers.active gauge: %w", err)
	}

	return nil
}
