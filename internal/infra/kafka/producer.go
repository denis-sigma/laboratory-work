package kafka

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	segmentkafka "github.com/segmentio/kafka-go"

	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
)

type TripCompletedEvent struct {
	EventID    string    `json:"event_id"`
	EventType  string    `json:"event_type"`
	TripID     string    `json:"trip_id"`
	UserID     string    `json:"user_id"`
	DriverID   string    `json:"driver_id"`
	Price      int64     `json:"price"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at"`
	OccurredAt time.Time `json:"occurred_at"`
}

type messageWriter interface {
	WriteMessages(context.Context, ...segmentkafka.Message) error
	Close() error
}

type Producer struct {
	writer  messageWriter
	topic   string
	metrics *telemetry.KafkaMetrics
}

func NewProducer(broker, topic string, metrics *telemetry.KafkaMetrics) *Producer {
	return &Producer{
		writer: &segmentkafka.Writer{
			Addr:         segmentkafka.TCP(strings.Split(broker, ",")...),
			Topic:        topic,
			Balancer:     &segmentkafka.Hash{},
			RequiredAcks: segmentkafka.RequireAll,
			BatchSize:    1, BatchTimeout: 50 * time.Millisecond,
			WriteTimeout: 2 * time.Second, MaxAttempts: 2,
		},
		topic:   topic,
		metrics: metrics,
	}
}

func (p *Producer) Close() error { return p.writer.Close() }

func (p *Producer) PublishTripCompleted(ctx context.Context, tripID, userID, driverID uuid.UUID, price int64, startedAt, finishedAt time.Time) error {
	started := time.Now()
	publishCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	event := TripCompletedEvent{
		EventID: uuid.NewString(), EventType: "trip.completed",
		TripID: tripID.String(), UserID: userID.String(), DriverID: driverID.String(),
		Price: price, StartedAt: startedAt.UTC(), FinishedAt: finishedAt.UTC(), OccurredAt: time.Now().UTC(),
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("marshal trip completed event: %w", err)
	}
	err = telemetry.PublishKafka(publishCtx, p.writer, p.topic, segmentkafka.Message{
		Key: []byte(tripID.String()), Value: payload,
		Headers: []segmentkafka.Header{
			{Key: "event_type", Value: []byte(event.EventType)},
			{Key: "event_id", Value: []byte(event.EventID)},
			{Key: "content-type", Value: []byte("application/json")},
		},
	})
	if p.metrics != nil {
		result := "ok"
		if err != nil {
			result = "error"
		}
		p.metrics.Published(ctx, event.EventType, result)
		p.metrics.PublishDuration(ctx, time.Since(started), p.topic)
	}
	return err
}
