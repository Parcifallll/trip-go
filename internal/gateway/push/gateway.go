package push

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/Parcifallll/trip-go/internal/generated/pushapi"
)

const (
	maxDrainBytes   = 64 << 10
	dialKeepAlive   = 30 * time.Second
	idleConnTimeout = 90 * time.Second
	maxIdleConns    = 100
	maxIdlePerHost  = 10
)

type Config struct {
	BaseURL string
	Timeout time.Duration
}

type StatusError struct {
	StatusCode int
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("push service responded with status %d", e.StatusCode)
}

type Gateway struct {
	client     *pushapi.Client
	httpClient *http.Client
	tracer     trace.Tracer
	propagator propagation.TextMapPropagator
}

func New(cfg Config, tracer trace.Tracer) (*Gateway, error) {
	if cfg.BaseURL == "" {
		return nil, errors.New("push service url must not be empty")
	}
	if cfg.Timeout <= 0 {
		return nil, errors.New("push service timeout must be positive")
	}

	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: cfg.Timeout, KeepAlive: dialKeepAlive}).DialContext,
		TLSHandshakeTimeout:   cfg.Timeout,
		ResponseHeaderTimeout: cfg.Timeout,
		IdleConnTimeout:       idleConnTimeout,
		MaxIdleConns:          maxIdleConns,
		MaxIdleConnsPerHost:   maxIdlePerHost,
	}
	httpClient := &http.Client{Transport: transport, Timeout: cfg.Timeout}

	client, err := pushapi.NewClient(cfg.BaseURL, pushapi.WithHTTPClient(httpClient))
	if err != nil {
		return nil, fmt.Errorf("create push client: %w", err)
	}

	return &Gateway{
		client:     client,
		httpClient: httpClient,
		tracer:     tracer,
		propagator: propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{}),
	}, nil
}

func (g *Gateway) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, span := g.tracer.Start(ctx, "push.send",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("http.request.method", http.MethodPost),
			attribute.String("push.kind", string(pushapi.REQUESTPOSITION)),
			attribute.String("trip.id", tripID.String()),
		),
	)
	defer span.End()

	status, err := g.send(ctx, tripID, driverID)
	if status != 0 {
		span.SetAttributes(attribute.Int("http.response.status_code", status))
	}
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "push request failed")

		return err
	}

	return nil
}

func (g *Gateway) Close() {
	g.httpClient.CloseIdleConnections()
}

func (g *Gateway) send(ctx context.Context, tripID, driverID uuid.UUID) (int, error) {
	data := map[string]string{"trip_id": tripID.String()}

	resp, err := g.client.SendPush(ctx, pushapi.SendPushJSONRequestBody{
		RequestId:   uuid.NewString(),
		RecipientId: driverID,
		Kind:        pushapi.REQUESTPOSITION,
		Data:        &data,
	}, g.inject)
	if err != nil {
		return 0, fmt.Errorf("send push request: %w", err)
	}
	defer resp.Body.Close()

	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBytes))

	if resp.StatusCode != http.StatusAccepted {
		return resp.StatusCode, &StatusError{StatusCode: resp.StatusCode}
	}

	return resp.StatusCode, nil
}

func (g *Gateway) inject(ctx context.Context, req *http.Request) error {
	g.propagator.Inject(ctx, propagation.HeaderCarrier(req.Header))

	return nil
}
