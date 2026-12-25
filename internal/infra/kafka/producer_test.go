package kafka

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/google/uuid"
	segmentkafka "github.com/segmentio/kafka-go"
)

type writerStub struct {
	messages []segmentkafka.Message
}

func (w *writerStub) WriteMessages(_ context.Context, messages ...segmentkafka.Message) error {
	w.messages = append(w.messages, messages...)
	return nil
}

func (w *writerStub) Close() error { return nil }

func TestProducerPublishTripCompleted(t *testing.T) {
	writer := &writerStub{}
	producer := &Producer{writer: writer, topic: "trip.events.v1"}
	tripID := uuid.New()
	userID := uuid.New()
	driverID := uuid.New()
	startedAt := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	finishedAt := startedAt.Add(time.Minute)

	if err := producer.PublishTripCompleted(context.Background(), tripID, userID, driverID, 1450, startedAt, finishedAt); err != nil {
		t.Fatalf("PublishTripCompleted returned error: %v", err)
	}
	if len(writer.messages) != 1 {
		t.Fatalf("messages = %d, want 1", len(writer.messages))
	}

	message := writer.messages[0]
	if string(message.Key) != tripID.String() {
		t.Fatalf("key = %q, want %q", message.Key, tripID)
	}
	header := make(map[string]string, len(message.Headers))
	for _, item := range message.Headers {
		header[item.Key] = string(item.Value)
	}
	if header["event_type"] != "trip.completed" || header["content-type"] != "application/json" {
		t.Fatalf("unexpected headers: %#v", header)
	}
	if _, err := uuid.Parse(header["event_id"]); err != nil {
		t.Fatalf("event_id header is not UUID: %v", err)
	}

	var event TripCompletedEvent
	if err := json.Unmarshal(message.Value, &event); err != nil {
		t.Fatalf("decode event: %v", err)
	}
	if event.EventID != header["event_id"] || event.EventType != "trip.completed" {
		t.Fatalf("event identity mismatch: %#v", event)
	}
	if event.TripID != tripID.String() || event.UserID != userID.String() || event.DriverID != driverID.String() || event.Price != 1450 {
		t.Fatalf("unexpected event fields: %#v", event)
	}
	if !event.StartedAt.Equal(startedAt) || !event.FinishedAt.Equal(finishedAt) || event.OccurredAt.IsZero() {
		t.Fatalf("unexpected event timestamps: %#v", event)
	}
}
