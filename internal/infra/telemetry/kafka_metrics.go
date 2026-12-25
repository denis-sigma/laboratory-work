package telemetry

import (
	"context"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

type KafkaMetrics struct {
	published       metric.Int64Counter
	publishDuration metric.Float64Histogram
	consumed        metric.Int64Counter
	lag             metric.Int64Gauge
}

func NewKafkaMetrics() (*KafkaMetrics, error) {
	meter := otel.Meter("tripgo/kafka")
	published, err := meter.Int64Counter("tripgo.events.published")
	if err != nil {
		return nil, err
	}
	duration, err := meter.Float64Histogram("messaging.publish.duration", metric.WithUnit("s"))
	if err != nil {
		return nil, err
	}
	consumed, err := meter.Int64Counter("tripgo.commands.consumed")
	if err != nil {
		return nil, err
	}
	lag, err := meter.Int64Gauge("tripgo.consumer.lag")
	if err != nil {
		return nil, err
	}
	return &KafkaMetrics{published: published, publishDuration: duration, consumed: consumed, lag: lag}, nil
}

func (m *KafkaMetrics) Published(ctx context.Context, eventType, result string) {
	m.published.Add(ctx, 1, metric.WithAttributes(attribute.String("event_type", eventType), attribute.String("result", result)))
}

func (m *KafkaMetrics) PublishDuration(ctx context.Context, duration time.Duration, destination string) {
	m.publishDuration.Record(ctx, duration.Seconds(), metric.WithAttributes(attribute.String("messaging.destination.name", destination)))
}

func (m *KafkaMetrics) Consumed(ctx context.Context, result string) {
	m.consumed.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (m *KafkaMetrics) Lag(ctx context.Context, lag int64) { m.lag.Record(ctx, lag) }
