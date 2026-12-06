package middleware

import (
	"context"
	"sync"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

var (
	grpcRequestsOnce sync.Once
	grpcRequests     metric.Int64Counter
	grpcDuration     metric.Float64Histogram
)

func Metrics() grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		start := time.Now()
		result, err := handler(ctx, req)
		recordRPC(ctx, info.FullMethod, start, err)
		return result, err
	}
}

func StreamMetrics() grpc.StreamServerInterceptor {
	return func(srv any, stream grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		start := time.Now()
		err := handler(srv, stream)
		recordRPC(stream.Context(), info.FullMethod, start, err)
		return err
	}
}

func recordRPC(ctx context.Context, method string, start time.Time, err error) {
	grpcRequestsOnce.Do(func() {
		meter := otel.Meter("tripgo/grpc")
		counter, counterErr := meter.Int64Counter("tripgo.grpc.requests")
		if counterErr == nil {
			grpcRequests = counter
		}
		duration, durationErr := meter.Float64Histogram("rpc.server.duration", metric.WithUnit("s"))
		if durationErr == nil {
			grpcDuration = duration
		}
	})
	code := status.Code(err)
	if grpcDuration != nil {
		grpcDuration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
			attribute.String("rpc.method", method),
			attribute.Int("rpc.grpc.status_code", int(code)),
		))
	}
	if grpcRequests != nil {
		grpcRequests.Add(ctx, 1, metric.WithAttributes(
			attribute.String("method", method),
			attribute.String("code", code.String()),
		))
	}
}
