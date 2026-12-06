package telemetry

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type grpcMetadata metadata.MD

func (m grpcMetadata) Get(key string) string {
	values := metadata.MD(m).Get(key)
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (m grpcMetadata) Set(key, value string) { metadata.MD(m).Set(key, value) }

func (m grpcMetadata) Keys() []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

func ExtractGRPC(ctx context.Context) context.Context {
	headers, _ := metadata.FromIncomingContext(ctx)
	return propagation.TraceContext{}.Extract(ctx, grpcMetadata(headers))
}

func GRPCClientTracing(ctx context.Context, method string, req, reply any, conn *grpc.ClientConn, invoke grpc.UnaryInvoker, opts ...grpc.CallOption) error {
	ctx, span := otel.Tracer("tripgo/grpc").Start(ctx, method,
		trace.WithSpanKind(trace.SpanKindClient), trace.WithAttributes(attribute.String("rpc.method", method)),
	)
	defer span.End()
	headers, _ := metadata.FromOutgoingContext(ctx)
	if headers == nil {
		headers = metadata.MD{}
	}
	propagation.TraceContext{}.Inject(ctx, grpcMetadata(headers))
	err := invoke(metadata.NewOutgoingContext(ctx, headers), method, req, reply, conn, opts...)
	span.SetAttributes(attribute.Int("rpc.grpc.status_code", int(status.Code(err))))
	RecordSpanError(span, err)
	return err
}
