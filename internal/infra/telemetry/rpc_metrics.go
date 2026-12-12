package telemetry

import (
	"context"
	"fmt"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type RPCMetrics struct {
	server metric.Float64Histogram
	client metric.Float64Histogram
}

func NewRPCMetrics(mp metric.MeterProvider) (*RPCMetrics, error) {
	meter := mp.Meter(instrumentationName)
	buckets := metric.WithExplicitBucketBoundaries(0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10)

	server, err := meter.Float64Histogram(
		"rpc.server.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of incoming gRPC calls."),
		buckets,
	)
	if err != nil {
		return nil, fmt.Errorf("create rpc.server.duration histogram: %w", err)
	}

	client, err := meter.Float64Histogram(
		"rpc.client.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of our outgoing gRPC calls."),
		buckets,
	)
	if err != nil {
		return nil, fmt.Errorf("create rpc.client.duration histogram: %w", err)
	}

	return &RPCMetrics{server: server, client: client}, nil
}

func (m *RPCMetrics) ServerCall(ctx context.Context, method string, code int, d time.Duration) {
	m.server.Record(ctx, d.Seconds(), rpcAttrs(method, code))
}

func (m *RPCMetrics) ClientCall(ctx context.Context, method string, code int, d time.Duration) {
	m.client.Record(ctx, d.Seconds(), rpcAttrs(method, code))
}

func rpcAttrs(method string, code int) metric.MeasurementOption {
	return metric.WithAttributes(
		attribute.String("rpc.method", method),
		attribute.Int("rpc.grpc.status_code", code),
	)
}
