// Package aiobservability records operational signals without business identifiers or payloads.
package aiobservability

import (
	"context"
	"errors"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/metric"
)

const namespace = "temperate.ai"

var (
	meter       = otel.Meter(namespace)
	duration, _ = meter.Float64Histogram("temperate_ai_operation_duration", metric.WithUnit("s"))
	events, _   = meter.Int64Counter("temperate_ai_events")
	tokens, _   = meter.Int64Counter("temperate_ai_reported_tokens")
	queueAge, _ = meter.Float64Histogram("temperate_ai_ingestion_queue_wait", metric.WithUnit("s"))
)

// Start accepts operation and outcome labels supplied by the application, never caller data.
func Start(ctx context.Context, operation string) (context.Context, func(string)) {
	started := time.Now()
	ctx, span := otel.Tracer(namespace).Start(ctx, "ai."+operation)
	return ctx, func(outcome string) {
		duration.Record(ctx, time.Since(started).Seconds(), metric.WithAttributes(
			attribute.String("operation", operation), attribute.String("outcome", outcome)))
		span.SetAttributes(attribute.String("outcome", outcome))
		if outcome == "error" || outcome == "timeout" || outcome == "unavailable" {
			span.SetStatus(codes.Error, outcome)
		}
		span.End()
	}
}

func Outcome(err error) string {
	switch {
	case err == nil:
		return "ok"
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	default:
		return "error"
	}
}

func Event(ctx context.Context, operation, outcome string) {
	events.Add(ctx, 1, metric.WithAttributes(attribute.String("operation", operation), attribute.String("outcome", outcome)))
}

func ReportTokens(ctx context.Context, input, output int64) {
	tokens.Add(ctx, input, metric.WithAttributes(attribute.String("direction", "input")))
	tokens.Add(ctx, output, metric.WithAttributes(attribute.String("direction", "output")))
}

func RecordQueueWait(ctx context.Context, wait time.Duration) {
	if wait >= 0 {
		queueAge.Record(ctx, wait.Seconds())
	}
}
