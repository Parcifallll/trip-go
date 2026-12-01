package telemetry_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/Parcifallll/trip-go/internal/infra/telemetry"
)

func newMetrics(t *testing.T) (*telemetry.PositionMetrics, *sdkmetric.ManualReader) {
	t.Helper()

	reader := sdkmetric.NewManualReader()
	mp := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader))
	t.Cleanup(func() { _ = mp.Shutdown(context.Background()) })

	m, err := telemetry.NewPositionMetrics(mp)
	if err != nil {
		t.Fatalf("new position metrics: %v", err)
	}

	return m, reader
}

func findMetric(t *testing.T, reader *sdkmetric.ManualReader, name string) metricdata.Metrics {
	t.Helper()

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("collect: %v", err)
	}

	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == name {
				return m
			}
		}
	}

	t.Fatalf("metric %q was not reported", name)

	return metricdata.Metrics{}
}

func sumByResult(t *testing.T, m metricdata.Metrics) map[string]int64 {
	t.Helper()

	sum, ok := m.Data.(metricdata.Sum[int64])
	if !ok {
		t.Fatalf("metric %q has data %T, want a sum", m.Name, m.Data)
	}

	got := make(map[string]int64)
	for _, dp := range sum.DataPoints {
		v, _ := dp.Attributes.Value(attribute.Key("result"))
		got[v.AsString()] = dp.Value
	}

	return got
}

func TestPositionMetrics_StaleChecksAreCountedByResult(t *testing.T) {
	m, reader := newMetrics(t)
	ctx := context.Background()

	m.StaleCheck(ctx, "queued")
	m.StaleCheck(ctx, "queued")
	m.StaleCheck(ctx, "dropped")

	got := sumByResult(t, findMetric(t, reader, "tripgo.stale_checks"))

	if got["queued"] != 2 || got["dropped"] != 1 {
		t.Fatalf("stale_checks = %v, want queued=2 dropped=1", got)
	}
}

func TestPositionMetrics_PositionRequestsAreCountedByResult(t *testing.T) {
	m, reader := newMetrics(t)
	ctx := context.Background()

	m.PositionRequest(ctx, "success")
	m.PositionRequest(ctx, "error")
	m.PositionRequest(ctx, "error")

	got := sumByResult(t, findMetric(t, reader, "tripgo.position_requests"))

	if got["success"] != 1 || got["error"] != 2 {
		t.Fatalf("position_requests = %v, want success=1 error=2", got)
	}
}

func TestPositionMetrics_PositionSaved(t *testing.T) {
	m, reader := newMetrics(t)

	m.PositionSaved(context.Background())

	sum, ok := findMetric(t, reader, "tripgo.positions.saved").Data.(metricdata.Sum[int64])
	if !ok || len(sum.DataPoints) != 1 || sum.DataPoints[0].Value != 1 {
		t.Fatalf("positions.saved = %+v, want one data point with value 1", sum)
	}
}

func TestPositionMetrics_DurationIsRecordedInSeconds(t *testing.T) {
	m, reader := newMetrics(t)

	m.PositionRequestDuration(context.Background(), "success", 250*time.Millisecond)

	hist, ok := findMetric(t, reader, "tripgo.position_requests.duration").Data.(metricdata.Histogram[float64])
	if !ok || len(hist.DataPoints) != 1 {
		t.Fatalf("duration = %+v, want one histogram data point", hist)
	}

	dp := hist.DataPoints[0]
	if dp.Count != 1 || dp.Sum != 0.25 {
		t.Errorf("count/sum = %d/%v, want 1/0.25", dp.Count, dp.Sum)
	}
}

func TestPositionMetrics_PoolGaugesReportCurrentValues(t *testing.T) {
	m, reader := newMetrics(t)

	if err := m.ObservePool(func() int { return 7 }, func() int { return 3 }); err != nil {
		t.Fatalf("observe pool: %v", err)
	}

	for name, want := range map[string]int64{
		"tripgo.position_requests.queue.size":     7,
		"tripgo.position_requests.workers.active": 3,
	} {
		gauge, ok := findMetric(t, reader, name).Data.(metricdata.Gauge[int64])
		if !ok || len(gauge.DataPoints) != 1 {
			t.Fatalf("%s = %+v, want one gauge data point", name, gauge)
		}
		if got := gauge.DataPoints[0].Value; got != want {
			t.Errorf("%s = %d, want %d", name, got, want)
		}
	}
}
