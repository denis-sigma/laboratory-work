package tripgrpc

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/goleak"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	"github.com/denis-sigma/laboratory-work/internal/grpc/middleware"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/watchpositions"
	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
)

func TestWatchOverGRPCAndTraceContext(t *testing.T) {
	defer goleak.VerifyNone(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	previous := otel.GetTracerProvider()
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	otel.SetTracerProvider(provider)
	defer func() {
		otel.SetTracerProvider(previous)
		if err := provider.Shutdown(context.WithoutCancel(ctx)); err != nil {
			t.Error(err)
		}
	}()
	ctx, root := provider.Tracer("test").Start(ctx, "upstream")
	defer root.End()

	hub, id := watchpositions.NewHub(2), uuid.New()
	service := NewServer(&fakeService{trip: domain.Trip{ID: id, Status: domain.TripStatusActive}})
	service.SetPositionHub(hub)
	server := grpc.NewServer(grpc.UnaryInterceptor(middleware.Tracing()), grpc.StreamInterceptor(middleware.StreamTracing()))
	tripv1.RegisterTripServiceServer(server, service)
	listener := bufconn.Listen(1 << 20)
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	defer func() {
		server.Stop()
		if err := <-served; err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Error(err)
		}
	}()
	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(telemetry.GRPCClientTracing),
	)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	client := tripv1.NewTripServiceClient(conn)
	if _, err := client.GetTrip(ctx, &tripv1.GetTripRequest{TripId: id.String()}); err != nil {
		t.Fatal(err)
	}
	headers := propagation.MapCarrier{}
	propagation.TraceContext{}.Inject(ctx, headers)
	stream, err := client.WatchTripPositions(metadata.NewOutgoingContext(ctx, metadata.New(headers)),
		&tripv1.WatchTripPositionsRequest{TripId: id.String()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := stream.Header(); err != nil {
		t.Fatal(err)
	}
	hub.PublishPosition(domain.Position{ID: 1, TripID: id, RecordedAt: time.Now().UTC()})
	if point, err := stream.Recv(); err != nil || point.GetId() != 1 {
		t.Fatalf("watch received %v, %v", point, err)
	}
	hub.FinishTrip(id)
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("watch did not end after finish: %v", err)
	}
	verifyRPCTrace(t, recorder.Ended(), root.SpanContext())
}

func verifyRPCTrace(t *testing.T, spans []sdktrace.ReadOnlySpan, root trace.SpanContext) {
	t.Helper()
	var clientSpan, serverSpan, streamSpan sdktrace.ReadOnlySpan
	for _, span := range spans {
		switch {
		case span.Name() == tripv1.TripService_GetTrip_FullMethodName && span.SpanKind() == trace.SpanKindClient:
			clientSpan = span
		case span.Name() == tripv1.TripService_GetTrip_FullMethodName && span.SpanKind() == trace.SpanKindServer:
			serverSpan = span
		case span.Name() == tripv1.TripService_WatchTripPositions_FullMethodName:
			streamSpan = span
		}
	}
	if clientSpan == nil || serverSpan == nil || streamSpan == nil {
		t.Fatal("expected gRPC client, unary server and stream server spans")
	}
	if clientSpan.Parent().SpanID() != root.SpanID() ||
		serverSpan.SpanContext().TraceID() != root.TraceID() ||
		serverSpan.Parent().SpanID() != clientSpan.SpanContext().SpanID() || !serverSpan.Parent().IsRemote() ||
		streamSpan.SpanContext().TraceID() != root.TraceID() ||
		streamSpan.Parent().SpanID() != root.SpanID() || !streamSpan.Parent().IsRemote() {
		t.Fatal("gRPC server did not continue the W3C trace")
	}
}
