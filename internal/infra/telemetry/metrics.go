package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/metric"
)

type TripMetrics struct {
	created   metric.Int64Counter
	completed metric.Int64Counter
	active    metric.Int64Gauge
}

func NewTripMetrics(mp metric.MeterProvider) (*TripMetrics, error) {
	meter := mp.Meter(instrumentationName)

	created, err := meter.Int64Counter(
		"tripgo.trips.created",
		metric.WithUnit("{trip}"),
		metric.WithDescription("Number of created trips."),
	)
	if err != nil {
		return nil, fmt.Errorf("create trips.created counter: %w", err)
	}

	completed, err := meter.Int64Counter(
		"tripgo.trips.completed",
		metric.WithUnit("{trip}"),
		metric.WithDescription("Number of completed trips."),
	)
	if err != nil {
		return nil, fmt.Errorf("create trips.completed counter: %w", err)
	}

	active, err := meter.Int64Gauge(
		"tripgo.trips.active",
		metric.WithUnit("{trip}"),
		metric.WithDescription("Number of active trips."),
	)
	if err != nil {
		return nil, fmt.Errorf("create trips.completed counter: %w", err)
	}

	return &TripMetrics{created: created, completed: completed}, nil
}

func (m *TripMetrics) TripCreated(ctx context.Context) {
	m.created.Add(ctx, 1)
}

func (m *TripMetrics) TripCompleted(ctx context.Context) {
	m.completed.Add(ctx, 1)
}

func (m *TripMetrics) TripActive(ctx context.Context) {
	res =
		m.active.Record(ctx, res)
}
