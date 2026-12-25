package middleware

import (
	"context"
	"log/slog"
	"runtime/debug"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	otelcodes "go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	grpccodes "google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
)

func Recovery(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (result any, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if logger != nil {
					logger.Error("panic в gRPC обработчике", "method", info.FullMethod, "panic", recovered, "stack", string(debug.Stack()))
				}
				result = nil
				err = status.Error(grpccodes.Internal, "internal error")
			}
		}()
		return handler(ctx, req)
	}
}

func StreamRecovery(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) (err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				if logger != nil {
					logger.Error("panic в gRPC stream обработчике", "method", info.FullMethod, "panic", recovered, "stack", string(debug.Stack()))
				}
				err = status.Error(grpccodes.Internal, "internal error")
			}
		}()
		return handler(srv, stream)
	}
}

func Logging(logger *slog.Logger) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		result, err := handler(ctx, req)
		if logger != nil {
			logger.InfoContext(ctx, "gRPC запрос", "method", info.FullMethod, "code", status.Code(err).String())
		}
		return result, err
	}
}

func StreamLogging(logger *slog.Logger) grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		err := handler(srv, stream)
		if logger != nil {
			logger.InfoContext(stream.Context(), "gRPC stream запрос", "method", info.FullMethod, "code", status.Code(err).String())
		}
		return err
	}
}

func Tracing() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		ctx, span := otel.Tracer("tripgo/grpc").Start(telemetry.ExtractGRPC(ctx), info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		span.SetAttributes(attribute.String("rpc.method", info.FullMethod))
		result, err := handler(ctx, req)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, status.Code(err).String())
		}
		return result, err
	}
}

func StreamTracing() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx, span := otel.Tracer("tripgo/grpc").Start(telemetry.ExtractGRPC(stream.Context()), info.FullMethod, trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()
		span.SetAttributes(attribute.String("rpc.method", info.FullMethod))
		err := handler(srv, &contextStream{ServerStream: stream, ctx: ctx})
		if err != nil {
			span.RecordError(err)
			span.SetStatus(otelcodes.Error, status.Code(err).String())
		}
		return err
	}
}

type contextStream struct {
	grpc.ServerStream
	ctx context.Context
}

func (s *contextStream) Context() context.Context { return s.ctx }
