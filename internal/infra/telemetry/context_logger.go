package telemetry

import (
	"context"
	"log/slog"

	"go.opentelemetry.io/otel/trace"
)

type ContextLogger struct {
	logger *slog.Logger
}

func NewContextLogger(logger *slog.Logger) *ContextLogger {
	return &ContextLogger{logger: logger}
}

func (l *ContextLogger) InfoContext(ctx context.Context, msg string, args ...any) {
	l.logContext(ctx, l.logger.InfoContext, msg, args...)
}

func (l *ContextLogger) ErrorContext(ctx context.Context, msg string, args ...any) {
	l.logContext(ctx, l.logger.ErrorContext, msg, args...)
}

func (l *ContextLogger) logContext(
	ctx context.Context,
	logFunc func(context.Context, string, ...any),
	msg string,
	args ...any,
) {
	spanContext := trace.SpanContextFromContext(ctx)
	if spanContext.IsValid() {
		args = append(args,
			"trace_id", spanContext.TraceID().String(),
			"span_id", spanContext.SpanID().String(),
		)
	}

	logFunc(ctx, msg, args...)
}
