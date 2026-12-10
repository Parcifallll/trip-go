package interceptor

import (
	"context"
	"log/slog"
	"runtime/debug"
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

// wrappedStream подменяет контекст потока: так спан трассировки доходит до обработчика.
type wrappedStream struct {
	grpc.ServerStream

	ctx context.Context
}

func (w *wrappedStream) Context() context.Context {
	return w.ctx
}

func StreamRecover(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) (err error) {
		defer func() {
			if r := recover(); r != nil {
				logger.ErrorContext(ss.Context(), "panic recovered",
					slog.String("method", methodName(info.FullMethod)),
					slog.Any("panic", r),
					slog.String("stack", string(debug.Stack())),
				)

				err = status.Error(codes.Internal, "internal error")
			}
		}()

		return next(srv, ss)
	}
}

func StreamTracing(tracer trace.Tracer) grpc.StreamServerInterceptor {
	propagator := propagation.NewCompositeTextMapPropagator(propagation.TraceContext{}, propagation.Baggage{})

	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
		ctx := ss.Context()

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

		err := next(srv, &wrappedStream{ServerStream: ss, ctx: ctx})

		code := status.Code(err)
		span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(code)))

		if isServerFault(code) {
			if err != nil {
				span.RecordError(err)
			}

			span.SetStatus(otelcodes.Error, code.String())
		}

		return err
	}
}

func StreamLogging(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
		start := time.Now()

		err := next(srv, ss)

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

		logger.LogAttrs(ss.Context(), level, "grpc stream finished", attrs...)

		return err
	}
}

func StreamMetrics(m metrics) grpc.StreamServerInterceptor {
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, next grpc.StreamHandler) error {
		start := time.Now()

		err := next(srv, ss)

		m.ServerCall(ss.Context(), methodName(info.FullMethod), int(status.Code(err)), time.Since(start))

		return err
	}
}
