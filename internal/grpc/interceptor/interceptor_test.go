package interceptor_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/grpc/interceptor"
)

var info = &grpc.UnaryServerInfo{FullMethod: "/tripgo.trip.v1.TripService/GetTrip"}

type recordedCall struct {
	method string
	code   int
}

type metricsRecorder struct {
	mu    sync.Mutex
	calls []recordedCall
}

func (m *metricsRecorder) ServerCall(_ context.Context, method string, code int, _ time.Duration) {
	m.mu.Lock()
	m.calls = append(m.calls, recordedCall{method: method, code: code})
	m.mu.Unlock()
}

func handlerReturning(resp any, err error) grpc.UnaryHandler {
	return func(context.Context, any) (any, error) { return resp, err }
}

func TestRecover_PanicBecomesInternal(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	_, err := interceptor.Recover(logger)(context.Background(), nil, info, func(context.Context, any) (any, error) {
		panic("boom")
	})

	if got := status.Code(err); got != codes.Internal {
		t.Errorf("code = %s, want %s", got, codes.Internal)
	}
}

func TestRecover_PassesResultsThrough(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	resp, err := interceptor.Recover(logger)(context.Background(), nil, info, handlerReturning("ok", nil))
	if err != nil || resp != "ok" {
		t.Errorf("got %v, %v, want ok, nil", resp, err)
	}
}

func TestMetrics_RecordsMethodAndCode(t *testing.T) {
	rec := &metricsRecorder{}
	intercept := interceptor.Metrics(rec)

	_, _ = intercept(context.Background(), nil, info, handlerReturning(nil, nil))
	_, _ = intercept(context.Background(), nil, info, handlerReturning(nil, status.Error(codes.NotFound, "no")))

	want := []recordedCall{
		{method: "tripgo.trip.v1.TripService/GetTrip", code: int(codes.OK)},
		{method: "tripgo.trip.v1.TripService/GetTrip", code: int(codes.NotFound)},
	}

	if len(rec.calls) != len(want) {
		t.Fatalf("calls = %v, want %v", rec.calls, want)
	}
	for i := range want {
		if rec.calls[i] != want[i] {
			t.Errorf("call %d = %v, want %v", i, rec.calls[i], want[i])
		}
	}
}

func TestLogging_ServerFaultIsLoggedAsErrorOnce(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))
	cause := errors.New("db is down")

	_, _ = interceptor.Logging(logger)(context.Background(), nil, info,
		handlerReturning(nil, status.Error(codes.Internal, "internal error")))
	_, _ = interceptor.Logging(logger)(context.Background(), nil, info,
		handlerReturning(nil, wrap(codes.Internal, cause)))

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d records, want 2: %s", len(lines), buf.String())
	}
	for _, line := range lines {
		if !strings.Contains(line, "level=ERROR") || !strings.Contains(line, "grpc_code=Internal") {
			t.Errorf("record = %s, want an ERROR with grpc_code=Internal", line)
		}
	}
}

func TestLogging_ClientErrorIsNotAnError(t *testing.T) {
	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, nil))

	_, _ = interceptor.Logging(logger)(context.Background(), nil, info,
		handlerReturning(nil, status.Error(codes.NotFound, "no")))

	if !strings.Contains(buf.String(), "level=INFO") {
		t.Errorf("record = %s, want level INFO for NOT_FOUND", buf.String())
	}
}

func TestTracing_ContinuesTheClientTrace(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	clientCtx, clientSpan := provider.Tracer("client").Start(context.Background(), "client call")
	defer clientSpan.End()

	md := metadata.MD{}
	propagation.TraceContext{}.Inject(clientCtx, carrier(md))
	serverCtx := metadata.NewIncomingContext(context.Background(), md)

	var seen trace.SpanContext

	_, err := interceptor.Tracing(provider.Tracer("server"))(serverCtx, nil, info,
		func(ctx context.Context, _ any) (any, error) {
			seen = trace.SpanContextFromContext(ctx)
			return nil, nil
		})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if seen.TraceID() != clientSpan.SpanContext().TraceID() {
		t.Errorf("trace id = %s, want the client's %s", seen.TraceID(), clientSpan.SpanContext().TraceID())
	}

	spans := recorder.Ended()
	if len(spans) != 1 {
		t.Fatalf("got %d ended spans, want 1", len(spans))
	}
	if spans[0].Name() != "tripgo.trip.v1.TripService/GetTrip" || spans[0].Parent().SpanID() != clientSpan.SpanContext().SpanID() {
		t.Errorf("span = %q with parent %s", spans[0].Name(), spans[0].Parent().SpanID())
	}
}

func TestTracing_ServerFaultMarksSpanAsError(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	_, _ = interceptor.Tracing(provider.Tracer("server"))(context.Background(), nil, info,
		handlerReturning(nil, status.Error(codes.Internal, "internal error")))
	_, _ = interceptor.Tracing(provider.Tracer("server"))(context.Background(), nil, info,
		handlerReturning(nil, status.Error(codes.NotFound, "no")))

	spans := recorder.Ended()
	if len(spans) != 2 {
		t.Fatalf("got %d spans, want 2", len(spans))
	}
	if spans[0].Status().Code.String() != "Error" {
		t.Errorf("INTERNAL span status = %v, want Error", spans[0].Status().Code)
	}
	if spans[1].Status().Code.String() == "Error" {
		t.Errorf("NOT_FOUND span must not be an error, got %v", spans[1].Status().Code)
	}
}

type carrier metadata.MD

func (c carrier) Get(key string) string {
	if v := metadata.MD(c).Get(key); len(v) > 0 {
		return v[0]
	}

	return ""
}

func (c carrier) Set(key, value string) { metadata.MD(c).Set(key, value) }

func (c carrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}

	return keys
}

type causedStatusError struct {
	st    *status.Status
	cause error
}

func wrap(code codes.Code, cause error) error {
	return &causedStatusError{st: status.New(code, "internal error"), cause: cause}
}

func (e *causedStatusError) Error() string              { return e.cause.Error() }
func (e *causedStatusError) GRPCStatus() *status.Status { return e.st }
func (e *causedStatusError) Unwrap() error              { return e.cause }

var streamInfo = &grpc.StreamServerInfo{FullMethod: "/tripgo.trip.v1.TripService/WatchTripPositions", IsServerStream: true}

type fakeServerStream struct {
	grpc.ServerStream

	ctx context.Context
}

func (s fakeServerStream) Context() context.Context { return s.ctx }

func TestStreamRecover_PanicBecomesInternal(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	err := interceptor.StreamRecover(logger)(nil, fakeServerStream{ctx: context.Background()}, streamInfo,
		func(any, grpc.ServerStream) error { panic("boom") })

	if got := status.Code(err); got != codes.Internal {
		t.Errorf("code = %s, want %s", got, codes.Internal)
	}
}

func TestStreamMetrics_RecordsMethodAndCode(t *testing.T) {
	rec := &metricsRecorder{}

	_ = interceptor.StreamMetrics(rec)(nil, fakeServerStream{ctx: context.Background()}, streamInfo,
		func(any, grpc.ServerStream) error { return status.Error(codes.ResourceExhausted, "slow") })

	if len(rec.calls) != 1 || rec.calls[0].method != "tripgo.trip.v1.TripService/WatchTripPositions" ||
		rec.calls[0].code != int(codes.ResourceExhausted) {
		t.Errorf("calls = %v", rec.calls)
	}
}

func TestStreamTracing_HandlerSeesTheSpan(t *testing.T) {
	provider := sdktrace.NewTracerProvider()
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	var seen trace.SpanContext

	err := interceptor.StreamTracing(provider.Tracer("server"))(nil, fakeServerStream{ctx: context.Background()}, streamInfo,
		func(_ any, ss grpc.ServerStream) error {
			seen = trace.SpanContextFromContext(ss.Context())
			return nil
		})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !seen.IsValid() {
		t.Error("the handler must run with the server span in its stream context")
	}
}
