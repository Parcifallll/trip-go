package push_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/Parcifallll/trip-go/internal/gateway/push"
	"github.com/Parcifallll/trip-go/internal/generated/pushapi"
)

var (
	tripID   = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	driverID = uuid.MustParse("22222222-2222-2222-2222-222222222222")
)

func newGateway(t *testing.T, baseURL string, timeout time.Duration) (*push.Gateway, *tracetest.SpanRecorder) {
	t.Helper()

	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	g, err := push.New(push.Config{BaseURL: baseURL, Timeout: timeout}, provider.Tracer("test"))
	if err != nil {
		t.Fatalf("new gateway: %v", err)
	}
	t.Cleanup(g.Close)

	return g, recorder
}

func acceptedHandler(t *testing.T, got *pushapi.PushRequest, gotTraceparent *string) http.HandlerFunc {
	t.Helper()

	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/push" {
			t.Errorf("request = %s %s, want POST /api/v1/push", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(got); err != nil {
			t.Errorf("decode body: %v", err)
		}
		*gotTraceparent = r.Header.Get("traceparent")

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{"message_id":"m-1","accepted_at":"2026-11-30T12:00:00Z"}`))
	}
}

func TestGateway_RequestPosition_Success(t *testing.T) {
	var (
		got         pushapi.PushRequest
		traceparent string
	)
	srv := httptest.NewServer(acceptedHandler(t, &got, &traceparent))
	t.Cleanup(srv.Close)

	g, recorder := newGateway(t, srv.URL, time.Second)

	if err := g.RequestPosition(context.Background(), tripID, driverID); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if got.Kind != pushapi.REQUESTPOSITION {
		t.Errorf("kind = %q, want %q", got.Kind, pushapi.REQUESTPOSITION)
	}
	if got.RecipientId != driverID {
		t.Errorf("recipient_id = %s, want %s", got.RecipientId, driverID)
	}
	if got.RequestId == "" {
		t.Error("request_id must not be empty")
	}
	if got.Data == nil || (*got.Data)["trip_id"] != tripID.String() {
		t.Errorf("data = %v, want trip_id %s", got.Data, tripID)
	}
	if traceparent == "" {
		t.Error("traceparent header must be propagated")
	}

	spans := recorder.Ended()
	if len(spans) != 1 || spans[0].Name() != "push.send" {
		t.Fatalf("spans = %v, want one push.send span", spans)
	}
	if spans[0].Status().Code == codes.Error {
		t.Errorf("span status = %v, want not error", spans[0].Status())
	}
}

func TestGateway_RequestPosition_StatusErrors(t *testing.T) {
	statuses := []int{
		http.StatusBadRequest,
		http.StatusTooManyRequests,
		http.StatusInternalServerError,
		http.StatusServiceUnavailable,
	}

	for _, status := range statuses {
		t.Run(http.StatusText(status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			t.Cleanup(srv.Close)

			g, recorder := newGateway(t, srv.URL, time.Second)

			err := g.RequestPosition(context.Background(), tripID, driverID)

			var statusErr *push.StatusError
			if !errors.As(err, &statusErr) {
				t.Fatalf("error = %v, want *push.StatusError", err)
			}
			if statusErr.StatusCode != status {
				t.Errorf("status code = %d, want %d", statusErr.StatusCode, status)
			}

			spans := recorder.Ended()
			if len(spans) != 1 || spans[0].Status().Code != codes.Error {
				t.Errorf("spans = %v, want one span with error status", spans)
			}
		})
	}
}

func TestGateway_RequestPosition_TransportError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	url := srv.URL
	srv.Close()

	g, _ := newGateway(t, url, time.Second)

	err := g.RequestPosition(context.Background(), tripID, driverID)

	if err == nil {
		t.Fatal("expected an error")
	}
	var statusErr *push.StatusError
	if errors.As(err, &statusErr) {
		t.Fatalf("a transport failure must not look like a status error: %v", err)
	}
}

func TestGateway_RequestPosition_Timeout(t *testing.T) {
	releaseHandler := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(
		_ http.ResponseWriter,
		r *http.Request,
	) {
		select {
		case <-r.Context().Done():
		case <-releaseHandler:
		}
	}))

	t.Cleanup(func() {
		close(releaseHandler)
		srv.Close()
	})

	g, _ := newGateway(t, srv.URL, 50*time.Millisecond)

	err := g.RequestPosition(context.Background(), tripID, driverID)

	if err == nil {
		t.Fatal("expected a timeout error")
	}

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}

	if _, ok := errors.AsType[*push.StatusError](err); ok {
		t.Fatalf("a timeout must not look like a status error: %v", err)
	}
}

func TestGateway_RequestPosition_ContextCancelled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)

	g, _ := newGateway(t, srv.URL, time.Second)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if err := g.RequestPosition(ctx, tripID, driverID); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want %v", err, context.Canceled)
	}
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	if _, err := push.New(push.Config{BaseURL: "", Timeout: time.Second}, nil); err == nil {
		t.Error("expected an error for an empty url")
	}
	if _, err := push.New(push.Config{BaseURL: "http://localhost", Timeout: 0}, nil); err == nil {
		t.Error("expected an error for a zero timeout")
	}
}
