package telemetry

import (
	"context"
	"strings"

	segmentkafka "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

type kafkaHeaders []segmentkafka.Header

func (h *kafkaHeaders) Get(key string) string {
	for i := len(*h) - 1; i >= 0; i-- {
		if strings.EqualFold((*h)[i].Key, key) {
			return string((*h)[i].Value)
		}
	}
	return ""
}

func (h *kafkaHeaders) Set(key, value string) {
	headers := make(kafkaHeaders, 0, len(*h)+1)
	for _, header := range *h {
		if !strings.EqualFold(header.Key, key) {
			headers = append(headers, header)
		}
	}
	headers = append(headers, segmentkafka.Header{Key: key, Value: []byte(value)})
	*h = headers
}

func (h *kafkaHeaders) Keys() []string {
	keys := make([]string, 0, len(*h))
	for _, header := range *h {
		keys = append(keys, header.Key)
	}
	return keys
}

type KafkaWriter interface {
	WriteMessages(context.Context, ...segmentkafka.Message) error
}

func PublishKafka(ctx context.Context, writer KafkaWriter, topic string, message segmentkafka.Message) error {
	ctx, span := otel.Tracer("tripgo/kafka").Start(ctx, "publish",
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(attribute.String("messaging.system", "kafka"), attribute.String("messaging.destination.name", topic)),
	)
	defer span.End()
	headers := kafkaHeaders(message.Headers)
	propagation.TraceContext{}.Inject(ctx, &headers)
	message.Headers = headers
	err := writer.WriteMessages(ctx, message)
	RecordSpanError(span, err)
	return err
}

func StartKafkaConsume(ctx context.Context, message segmentkafka.Message) (context.Context, trace.Span) {
	headers := kafkaHeaders(message.Headers)
	ctx = propagation.TraceContext{}.Extract(ctx, &headers)
	return otel.Tracer("tripgo/kafka").Start(ctx, "consume",
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "kafka"),
			attribute.String("messaging.destination.name", message.Topic),
			attribute.Int("messaging.destination.partition.id", message.Partition),
			attribute.Int64("messaging.kafka.offset", message.Offset),
		),
	)
}

func RecordSpanError(span trace.Span, err error) {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
}
