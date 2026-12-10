package telemetry

import (
	"context"
	"fmt"

	"go.opentelemetry.io/otel/metric"
)

type WatchMetrics struct {
	meter      metric.Meter
	slowClosed metric.Int64Counter
}

func NewWatchMetrics(mp metric.MeterProvider) (*WatchMetrics, error) {
	meter := mp.Meter(instrumentationName)

	slowClosed, err := meter.Int64Counter(
		"tripgo.position_streams.slow_closed",
		metric.WithUnit("{stream}"),
		metric.WithDescription("Streams closed because the client could not keep up."),
	)
	if err != nil {
		return nil, fmt.Errorf("create position_streams.slow_closed counter: %w", err)
	}

	return &WatchMetrics{meter: meter, slowClosed: slowClosed}, nil
}

func (m *WatchMetrics) SlowConsumerClosed() {
	m.slowClosed.Add(context.Background(), 1)
}

func (m *WatchMetrics) ObserveSubscribers(subscribers func() int64) error {
	gauge, err := m.meter.Int64ObservableGauge(
		"tripgo.position_streams.active",
		metric.WithUnit("{stream}"),
		metric.WithDescription("Open WatchTripPositions streams."),
	)
	if err != nil {
		return fmt.Errorf("create position_streams.active gauge: %w", err)
	}

	_, err = m.meter.RegisterCallback(func(_ context.Context, o metric.Observer) error {
		o.ObserveInt64(gauge, subscribers())

		return nil
	}, gauge)
	if err != nil {
		return fmt.Errorf("register position_streams.active callback: %w", err)
	}

	return nil
}
