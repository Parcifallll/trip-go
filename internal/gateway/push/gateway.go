package push

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	pushv1 "github.com/Parcifallll/trip-go/internal/generated/push/v1"
)

type Config struct {
	Addr    string
	Timeout time.Duration
}

type metrics interface {
	ClientCall(ctx context.Context, method string, code int, d time.Duration)
}

type CallError struct {
	Code codes.Code
	Err  error
}

func (e *CallError) Error() string {
	return fmt.Sprintf("push service call failed with code %s: %v", e.Code, e.Err)
}

func (e *CallError) Unwrap() error {
	return e.Err
}

type Gateway struct {
	conn    *grpc.ClientConn
	client  pushv1.PushServiceClient
	tracer  trace.Tracer
	timeout time.Duration
}

func New(cfg Config, tracer trace.Tracer, metrics metrics) (*Gateway, error) {
	if cfg.Addr == "" {
		return nil, errors.New("push service address must not be empty")
	}
	if cfg.Timeout <= 0 {
		return nil, errors.New("push service timeout must be positive")
	}

	conn, err := grpc.NewClient(
		cfg.Addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithChainUnaryInterceptor(clientInterceptor(metrics)),
	)
	if err != nil {
		return nil, fmt.Errorf("create push service client: %w", err)
	}

	return &Gateway{
		conn:    conn,
		client:  pushv1.NewPushServiceClient(conn),
		tracer:  tracer,
		timeout: cfg.Timeout,
	}, nil
}

func (g *Gateway) Close() error {
	return g.conn.Close()
}

func (g *Gateway) RequestPosition(ctx context.Context, tripID, driverID uuid.UUID) error {
	ctx, span := g.tracer.Start(ctx, "push.send",
		trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(
			attribute.String("rpc.system", "grpc"),
			attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
			attribute.String("push.kind", pushv1.PushKind_PUSH_KIND_REQUEST_POSITION.String()),
			attribute.String("trip.id", tripID.String()),
		),
	)
	defer span.End()

	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	_, err := g.client.SendPush(ctx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	})

	code := status.Code(err)
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))

	if err != nil {
		span.RecordError(err)
		span.SetStatus(otelcodes.Error, code.String())

		return &CallError{Code: code, Err: err}
	}

	return nil
}

type metadataCarrier metadata.MD

func (c metadataCarrier) Get(key string) string {
	if values := metadata.MD(c).Get(key); len(values) > 0 {
		return values[0]
	}

	return ""
}

func (c metadataCarrier) Set(key, value string) {
	metadata.MD(c).Set(key, value)
}

func (c metadataCarrier) Keys() []string {
	keys := make([]string, 0, len(c))
	for k := range c {
		keys = append(keys, k)
	}

	return keys
}

func clientInterceptor(m metrics) grpc.UnaryClientInterceptor {
	propagator := propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

	return func(
		ctx context.Context,
		method string,
		req, reply any,
		cc *grpc.ClientConn,
		invoker grpc.UnaryInvoker,
		opts ...grpc.CallOption,
	) error {
		md, ok := metadata.FromOutgoingContext(ctx)
		if ok {
			md = md.Copy()
		} else {
			md = metadata.MD{}
		}

		propagator.Inject(ctx, metadataCarrier(md))
		ctx = metadata.NewOutgoingContext(ctx, md)

		start := time.Now()
		err := invoker(ctx, method, req, reply, cc, opts...)

		if m != nil {
			m.ClientCall(ctx, trimMethod(method), int(status.Code(err)), time.Since(start))
		}

		return err
	}
}

func trimMethod(method string) string {
	if len(method) > 0 && method[0] == '/' {
		return method[1:]
	}

	return method
}
