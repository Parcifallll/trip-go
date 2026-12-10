package interceptor

import (
	"context"
	"log/slog"
	"runtime/debug"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type metrics interface {
	ServerCall(ctx context.Context, method string, code int, d time.Duration)
}

func methodName(fullMethod string) string {
	return strings.TrimPrefix(fullMethod, "/")
}

// isServerFault отвечает на вопрос, считать ли код ошибкой сервера (по семантике OpenTelemetry).
func isServerFault(code codes.Code) bool {
	switch code {
	case codes.Unknown, codes.DeadlineExceeded, codes.Unimplemented, codes.Internal, codes.Unavailable, codes.DataLoss:
		return true
	default:
		return false
	}
}

// Recover превращает панику в INTERNAL. Стоит ближе всех к обработчику, поэтому
// трассировка, лог и метрики видят уже готовый ответ.
func Recover(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (resp any, err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(ctx, "panic recovered",
					slog.String("method", methodName(info.FullMethod)),
					slog.Any("panic", r),
					slog.String("stack", string(debug.Stack())),
				)

				resp, err = nil, status.Error(codes.Internal, "internal error")
			}
		}()

		return next(ctx, req)
	}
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

// Tracing продолжает трейс клиента (traceparent из метаданных) или начинает новый.
func Tracing(tracer trace.Tracer) grpc.UnaryServerInterceptor {
	propagator := propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if md, ok := metadata.FromIncomingContext(ctx); ok {
			ctx = propagator.Extract(ctx, metadataCarrier(md))
		}

		method := methodName(info.FullMethod)

		ctx, span := tracer.Start(ctx, method,
			trace.WithSpanKind(trace.SpanKindServer),
			trace.WithAttributes(
				attribute.String("rpc.system", "grpc"),
				attribute.String("rpc.method", method),
			),
		)
		defer span.End()

		resp, err := next(ctx, req)

		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))

		if isServerFault(code) {
			if err != nil {
				span.RecordError(err)
			}

			span.SetStatus(otelcodes.Error, code.String())
		}

		return resp, err
	}
}

func Logging(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()

		resp, err := next(ctx, req)

		code := status.Code(err)
		level := slog.LevelInfo

		attrs := []slog.Attr{
			slog.String("method", methodName(info.FullMethod)),
			slog.String("grpc_code", code.String()),
			slog.Int64("duration_ms", time.Since(start).Milliseconds()),
		}

		if isServerFault(code) {
			level = slog.LevelError
			if err != nil {
				attrs = append(attrs, slog.Any("error", err))
			}
		}

		logger.LogAttrs(ctx, level, "grpc request handled", attrs...)

		return resp, err
	}
}

func Metrics(m metrics) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		start := time.Now()

		resp, err := next(ctx, req)

		m.ServerCall(ctx, methodName(info.FullMethod), int(status.Code(err)), time.Since(start))

		return resp, err
	}
}
