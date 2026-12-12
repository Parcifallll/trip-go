package kafka

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
)

type captureHandler struct {
	spanContext trace.SpanContext
	record      Record
}

func (h *captureHandler) Handle(ctx context.Context, rec Record) error {
	h.spanContext = trace.SpanContextFromContext(ctx)
	h.record = rec

	return nil
}

// Цепочка publish → consume: consumer достаёт traceparent из заголовков сообщения и продолжает
// тот же трейс, а не начинает новый.
func TestConsumer_ContinuesTheTraceOfThePublisher(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	propagator := propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

	// сторона producer: спан publish и запись контекста в заголовки, как делает Producer.Publish
	publishCtx, publishSpan := provider.Tracer("producer").Start(context.Background(), "publish trip.commands.v1",
		trace.WithSpanKind(trace.SpanKindProducer))

	headers := []Header{{Key: "content-type", Value: []byte("application/json")}}
	propagator.Inject(publishCtx, headerCarrier{headers: &headers})
	publishSpan.End()

	// сторона consumer
	handler := &captureHandler{}
	c := &Consumer{
		handler:       handler,
		tracer:        provider.Tracer("consumer"),
		logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		propagator:    propagator,
		handleTimeout: time.Second,
		group:         "trip-service",
	}

	err := c.handleRecord(context.Background(), &kgo.Record{
		Topic:     "trip.commands.v1",
		Partition: 1,
		Offset:    5,
		Key:       []byte("driver"),
		Value:     []byte("{}"),
		Headers:   toKgoHeaders(headers),
	})
	if err != nil {
		t.Fatalf("handleRecord: %v", err)
	}

	if handler.spanContext.TraceID() != publishSpan.SpanContext().TraceID() {
		t.Errorf("handler trace id = %s, want the publisher's %s",
			handler.spanContext.TraceID(), publishSpan.SpanContext().TraceID())
	}

	var consume sdktrace.ReadOnlySpan

	for _, s := range recorder.Ended() {
		if s.Name() == "consume trip.commands.v1" {
			consume = s
		}
	}

	if consume == nil {
		t.Fatal("no consume span was recorded")
	}
	if consume.Parent().SpanID() != publishSpan.SpanContext().SpanID() {
		t.Errorf("consume span parent = %s, want the publish span %s",
			consume.Parent().SpanID(), publishSpan.SpanContext().SpanID())
	}
	if consume.SpanKind() != trace.SpanKindConsumer {
		t.Errorf("span kind = %v, want consumer", consume.SpanKind())
	}
	if handler.record.Topic != "trip.commands.v1" || handler.record.Offset != 5 {
		t.Errorf("record = %+v", handler.record)
	}
}

func TestConsumer_HandlerErrorAndPanicAreReturned(t *testing.T) {
	provider := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	c := &Consumer{
		tracer:        provider.Tracer("consumer"),
		logger:        slog.New(slog.NewTextHandler(io.Discard, nil)),
		propagator:    propagation.TraceContext{},
		handleTimeout: time.Second,
	}

	c.handler = handlerFunc(func(context.Context, Record) error { panic("boom") })
	if err := c.handleRecord(context.Background(), &kgo.Record{Topic: "t"}); err == nil {
		t.Error("a panic in the handler must become an error, not crash the consumer")
	}
}

type handlerFunc func(context.Context, Record) error

func (f handlerFunc) Handle(ctx context.Context, rec Record) error { return f(ctx, rec) }
