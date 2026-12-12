package kafka

import (
	"context"
	"testing"

	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

func TestHeaderCarrier_SetOverwritesAndGetReads(t *testing.T) {
	headers := []Header{{Key: "event_type", Value: []byte("trip.completed")}}
	c := headerCarrier{headers: &headers}

	c.Set("traceparent", "a")
	c.Set("traceparent", "b")

	if got := c.Get("traceparent"); got != "b" {
		t.Errorf("traceparent = %q, want b", got)
	}
	if got := c.Get("event_type"); got != "trip.completed" {
		t.Errorf("event_type = %q", got)
	}
	if len(headers) != 2 {
		t.Errorf("got %d headers, want 2 (set must not duplicate keys)", len(headers))
	}
	if got := c.Get("missing"); got != "" {
		t.Errorf("missing = %q, want empty", got)
	}
	if keys := c.Keys(); len(keys) != 2 {
		t.Errorf("keys = %v, want 2", keys)
	}
}

func TestHeaderCarrier_TraceContextSurvivesTheBroker(t *testing.T) {
	propagator := propagation.TraceContext{}

	traceID, _ := trace.TraceIDFromHex("4bf92f3577b34da6a3ce929d0e0e4736")
	spanID, _ := trace.SpanIDFromHex("00f067aa0ba902b7")
	sc := trace.NewSpanContext(trace.SpanContextConfig{TraceID: traceID, SpanID: spanID, TraceFlags: trace.FlagsSampled})

	var headers []Header
	propagator.Inject(trace.ContextWithSpanContext(context.Background(), sc), headerCarrier{headers: &headers})

	got := trace.SpanContextFromContext(propagator.Extract(context.Background(), headerCarrier{headers: &headers}))
	if got.TraceID() != traceID || got.SpanID() != spanID {
		t.Errorf("extracted %s/%s, want %s/%s", got.TraceID(), got.SpanID(), traceID, spanID)
	}
}
