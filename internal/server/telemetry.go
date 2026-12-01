package server

import (
	"context"
	"log/slog"
	"time"

	"github.com/go-kratos/kratos/v3/errors"
	"github.com/go-kratos/kratos/v3/middleware"
	"github.com/go-kratos/kratos/v3/transport"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

// requestTelemetry records the registered operation and status without payloads,
// peer metadata or raw error messages.
func requestTelemetry(logger *slog.Logger, tracing bool) middleware.Middleware {
	return func(handler middleware.Handler) middleware.Handler {
		return func(ctx context.Context, request any) (response any, err error) {
			operation := ""
			var span trace.Span
			if tr, ok := transport.FromServerContext(ctx); ok {
				operation = tr.Operation()
				if tracing {
					ctx = propagation.TraceContext{}.Extract(ctx, tr.RequestHeader())
					ctx, span = otel.Tracer("temperate.server").Start(ctx, operation, trace.WithSpanKind(trace.SpanKindServer))
				}
			}
			started := time.Now()
			defer func() {
				panicked := recover() != nil
				if panicked {
					response = nil
					err = errors.InternalServer("UNKNOWN", "unknown request error")
				}
				status := errors.Code(err)
				if logger != nil {
					level := slog.LevelInfo
					if status >= 500 {
						level = slog.LevelError
					}
					logger.LogAttrs(ctx, level, "server request",
						slog.String("operation", operation), slog.Int("status", status), slog.Bool("panic", panicked),
						slog.Float64("latency_seconds", time.Since(started).Seconds()))
				}
				if span != nil {
					if status >= 500 {
						span.SetStatus(codes.Error, "server error")
					}
					span.End()
				}
			}()
			return handler(ctx, request)
		}
	}
}
