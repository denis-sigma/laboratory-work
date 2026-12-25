package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	segmentkafka "github.com/segmentio/kafka-go"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

const (
	testCommandsTopic = "trip.commands.v1"
	testDLQTopic      = "trip.commands.v1.dlq"
	testContentType   = "content-type"
)

type consumerReaderStub struct {
	commits  []segmentkafka.Message
	pending  []segmentkafka.Message
	onCommit func() error
}

func (r *consumerReaderStub) FetchMessage(ctx context.Context) (segmentkafka.Message, error) {
	if len(r.pending) > 0 {
		message := r.pending[0]
		r.pending = r.pending[1:]
		return message, nil
	}
	<-ctx.Done()
	return segmentkafka.Message{}, ctx.Err()
}

func (r *consumerReaderStub) CommitMessages(_ context.Context, messages ...segmentkafka.Message) error {
	r.commits = append(r.commits, messages...)
	if r.onCommit != nil {
		return r.onCommit()
	}
	return nil
}
func (r *consumerReaderStub) Close() error { return nil }

type consumerWriterStub struct {
	messages []segmentkafka.Message
}

func (w *consumerWriterStub) WriteMessages(_ context.Context, messages ...segmentkafka.Message) error {
	w.messages = append(w.messages, messages...)
	return nil
}
func (w *consumerWriterStub) Close() error { return nil }

type commandStoreStub struct {
	processed bool
	locks     int
	claims    int
}

func (s *commandStoreStub) Lock(context.Context, uuid.UUID) error { s.locks++; return nil }
func (s *commandStoreStub) IsProcessed(context.Context, uuid.UUID) (bool, error) {
	return s.processed, nil
}

func (s *commandStoreStub) Claim(context.Context, uuid.UUID, uuid.UUID) (bool, error) {
	s.claims++
	return true, nil
}

type consumerServiceStub struct {
	creates int
	input   usecase.CreateTripInput
}

func (s *consumerServiceStub) Create(_ context.Context, input usecase.CreateTripInput) (domain.Trip, error) {
	s.creates++
	s.input = input
	return domain.Trip{ID: input.TripID, Status: domain.TripStatusActive}, nil
}

type consumerTxStub struct{}

func (consumerTxStub) Do(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func validCommandPayload(t *testing.T, commandID, driverID uuid.UUID) []byte {
	t.Helper()
	payload := Command{
		CommandID: commandID.String(),
		UserID:    uuid.NewString(),
		DriverID:  driverID.String(),
		StartPoint: commandCoordinates{
			Latitude:  1,
			Longitude: 2,
		},
		EndPoint: commandCoordinates{
			Latitude:  3,
			Longitude: 4,
		},
		Price:    1450,
		IssuedAt: time.Now().UTC(),
	}
	value, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func newConsumerTestSubject(reader *consumerReaderStub, dlq *consumerWriterStub, store *commandStoreStub, service *consumerServiceStub) *Consumer {
	return &Consumer{
		reader: reader, dlq: dlq, commandDB: store, service: service,
		txManager: consumerTxStub{}, mainTopic: testCommandsTopic, dlqTopic: testDLQTopic,
	}
}

func TestHandleMessageValidCommand(t *testing.T) {
	reader, dlq := &consumerReaderStub{}, &consumerWriterStub{}
	store, service := &commandStoreStub{}, &consumerServiceStub{}
	consumer := newConsumerTestSubject(reader, dlq, store, service)
	driverID := uuid.New()
	message := segmentkafka.Message{Value: validCommandPayload(t, uuid.New(), driverID), Partition: 0, Offset: 10}

	if !consumer.handleMessage(context.Background(), message) {
		t.Fatal("expected message to be handled")
	}
	if store.locks != 1 || store.claims != 1 || service.creates != 1 || len(reader.commits) != 1 || len(dlq.messages) != 0 {
		t.Fatalf("unexpected processing state: locks=%d claims=%d creates=%d commits=%d dlq=%d", store.locks, store.claims, service.creates, len(reader.commits), len(dlq.messages))
	}
	if reader.commits[0].Offset != message.Offset || service.input.DriverID != driverID ||
		service.input.TripID == uuid.Nil || service.input.UserID == uuid.Nil || service.input.Price != 1450 ||
		service.input.StartPoint != (domain.Coordinates{Latitude: 1, Longitude: 2}) ||
		service.input.EndPoint != (domain.Coordinates{Latitude: 3, Longitude: 4}) {
		t.Fatalf("unexpected commit or create input: %+v", service.input)
	}
}

func TestHandleMessageDuplicate(t *testing.T) {
	reader, dlq := &consumerReaderStub{}, &consumerWriterStub{}
	store, service := &commandStoreStub{processed: true}, &consumerServiceStub{}
	consumer := newConsumerTestSubject(reader, dlq, store, service)
	message := segmentkafka.Message{Value: validCommandPayload(t, uuid.New(), uuid.New()), Partition: 0, Offset: 10}

	if !consumer.handleMessage(context.Background(), message) {
		t.Fatal("expected duplicate to be committed")
	}
	if service.creates != 0 || store.locks != 1 || store.claims != 0 || len(dlq.messages) != 0 || len(reader.commits) != 1 || reader.commits[0].Offset != message.Offset {
		t.Fatalf("unexpected duplicate state: creates=%d commits=%d dlq=%d", service.creates, len(reader.commits), len(dlq.messages))
	}
}

func TestRunDLQThenValidMessage(t *testing.T) {
	reader, dlq := &consumerReaderStub{}, &consumerWriterStub{}
	store, service := &commandStoreStub{}, &consumerServiceStub{}
	consumer := newConsumerTestSubject(reader, dlq, store, service)
	broken := segmentkafka.Message{
		Topic: testCommandsTopic, Value: []byte(`{"broken":true}`), Partition: 0, Offset: 10,
		Headers: []segmentkafka.Header{{Key: testContentType, Value: []byte("application/json")}},
	}
	valid := segmentkafka.Message{Topic: testCommandsTopic, Value: validCommandPayload(t, uuid.New(), uuid.New()), Partition: 0, Offset: 11}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	reader.pending = []segmentkafka.Message{broken, valid}
	reader.onCommit = func() error {
		if len(reader.commits) == 2 {
			cancel()
		}
		return nil
	}
	consumer.Run(ctx, ctx)
	if len(dlq.messages) != 1 || len(reader.commits) != 2 || service.creates != 1 {
		t.Fatalf("unexpected DLQ state: dlq=%d commits=%d creates=%d", len(dlq.messages), len(reader.commits), service.creates)
	}
	if reader.commits[0].Offset != 10 || reader.commits[1].Offset != 11 {
		t.Fatal("offsets committed out of order")
	}
	if !slices.Equal(dlq.messages[0].Value, broken.Value) || len(dlq.messages[0].Headers) != 7 {
		t.Fatalf("unexpected DLQ message: %#v", dlq.messages[0])
	}
	headers := make(map[string]string)
	for _, header := range dlq.messages[0].Headers {
		headers[header.Key] = string(header.Value)
	}
	for key, want := range map[string]string{
		"dlq.reason": "processing_error", "dlq.original_topic": testCommandsTopic,
		"dlq.original_partition": "0", "dlq.original_offset": "10", testContentType: "application/json",
	} {
		if headers[key] != want {
			t.Errorf("%s = %q, want %q", key, headers[key], want)
		}
	}
	if headers["dlq.error"] == "" {
		t.Error("missing DLQ error")
	}
	if _, err := time.Parse(time.RFC3339, headers["dlq.occurred_at"]); err != nil {
		t.Errorf("invalid DLQ time: %v", err)
	}
}

func TestRunReopensReaderAfterCommitFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	first := segmentkafka.Message{Value: validCommandPayload(t, uuid.New(), uuid.New()), Offset: 10}
	second := segmentkafka.Message{Value: validCommandPayload(t, uuid.New(), uuid.New()), Offset: 11}
	failed := &consumerReaderStub{pending: []segmentkafka.Message{first, second}, onCommit: func() error {
		return errors.New("broker unavailable")
	}}
	reopened := &consumerReaderStub{pending: []segmentkafka.Message{first, second}}
	reopened.onCommit = func() error {
		if len(reopened.commits) == 2 {
			cancel()
		}
		return nil
	}
	consumer := newConsumerTestSubject(failed, &consumerWriterStub{}, &commandStoreStub{}, &consumerServiceStub{})
	consumer.newReader = func() messageReader { return reopened }
	consumer.Run(ctx, ctx)
	if len(failed.commits) != 1 || failed.commits[0].Offset != 10 ||
		len(reopened.commits) != 2 || reopened.commits[0].Offset != 10 || reopened.commits[1].Offset != 11 {
		t.Fatalf("unexpected offsets before and after restart: %v, %v", failed.commits, reopened.commits)
	}
}

func TestProcessRejectsInvalidJSON(t *testing.T) {
	err := (&Consumer{}).process(context.Background(), segmentkafka.Message{Value: []byte("{")})
	if err == nil {
		t.Fatal("expected invalid JSON error")
	}
}

func TestProcessRejectsInvalidCommandID(t *testing.T) {
	err := (&Consumer{}).process(context.Background(), segmentkafka.Message{Value: []byte(`{"command_id":"bad"}`)})
	if err == nil {
		t.Fatal("expected invalid command_id error")
	}
}

func TestValidateCommandPayloadRejectsMissingAndNullFields(t *testing.T) {
	valid := `{"command_id":"dddddddd-dddd-4ddd-8ddd-dddddddddddd","user_id":"5cb72c04-7650-45c9-a79b-bcdba0631e0c","driver_id":"66666666-6666-4666-8666-666666666666","start_point":{"latitude":0,"longitude":0},"end_point":{"latitude":1,"longitude":1},"price":0,"issued_at":"2026-12-02T15:00:00Z"}`
	if err := validateCommandPayload([]byte(valid)); err != nil {
		t.Fatalf("valid payload rejected: %v", err)
	}
	for _, payload := range []string{
		`{"command_id":"x"}`,
		`{"command_id":"x","user_id":"x","driver_id":"x","start_point":{},"end_point":{"latitude":1,"longitude":1},"price":0,"issued_at":"2026-12-02T15:00:00Z"}`,
		`{"command_id":"x","user_id":"x","driver_id":"x","start_point":null,"end_point":{"latitude":1,"longitude":1},"price":0,"issued_at":"2026-12-02T15:00:00Z"}`,
	} {
		if err := validateCommandPayload([]byte(payload)); err == nil {
			t.Fatalf("expected invalid payload: %s", payload)
		}
	}
}
