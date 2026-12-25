package push

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	pushv1 "github.com/denis-sigma/laboratory-work/internal/generated/push/v1"
	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
)

type GRPCClient struct {
	conn     *grpc.ClientConn
	client   pushv1.PushServiceClient
	timeout  time.Duration
	logger   *slog.Logger
	errors   metric.Int64Counter
	duration metric.Float64Histogram
}

func NewGRPCClient(addr string, timeout time.Duration, loggers ...*slog.Logger) (*GRPCClient, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithUnaryInterceptor(telemetry.GRPCClientTracing),
	)
	if err != nil {
		return nil, fmt.Errorf("connect Push Service: %w", err)
	}
	var logger *slog.Logger
	if len(loggers) > 0 {
		logger = loggers[0]
	}
	meter := otel.Meter("tripgo/push")
	errors, err := meter.Int64Counter("tripgo.push.grpc.errors")
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("create Push metrics: %w", err)
	}
	duration, err := meter.Float64Histogram("rpc.client.duration", metric.WithUnit("s"))
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("create Push duration metric: %w", err)
	}
	return &GRPCClient{conn: conn, client: pushv1.NewPushServiceClient(conn), timeout: timeout, logger: logger, errors: errors, duration: duration}, nil
}

func (c *GRPCClient) Close() error { return c.conn.Close() }

func (c *GRPCClient) RequestPosition(ctx context.Context, driverID, tripID uuid.UUID) error {
	requestCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	start := time.Now()
	_, err := c.client.SendPush(requestCtx, &pushv1.SendPushRequest{
		RequestId:   uuid.NewString(),
		RecipientId: driverID.String(),
		Kind:        pushv1.PushKind_PUSH_KIND_REQUEST_POSITION,
		Data:        map[string]string{"trip_id": tripID.String()},
	})
	code := status.Code(err)
	c.duration.Record(ctx, time.Since(start).Seconds(), metric.WithAttributes(
		attribute.String("rpc.method", pushv1.PushService_SendPush_FullMethodName),
		attribute.Int("rpc.grpc.status_code", int(code)),
	))
	if err == nil {
		return nil
	}
	if c.errors != nil {
		c.errors.Add(context.WithoutCancel(ctx), 1, metric.WithAttributes(attribute.String("grpc_code", code.String())))
	}
	if c.logger != nil {
		c.logger.Warn("ошибка запроса Push Service", "grpc_code", code.String(), "error", err)
	}
	return fmt.Errorf("push service request (%s): %w", code, err)
}
