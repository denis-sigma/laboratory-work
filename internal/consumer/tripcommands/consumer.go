package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/google/uuid"
	segmentkafka "github.com/segmentio/kafka-go"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
	"github.com/denis-sigma/laboratory-work/internal/repository/commands"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

type Command struct {
	CommandID  string             `json:"command_id"`
	UserID     string             `json:"user_id"`
	DriverID   string             `json:"driver_id"`
	StartPoint commandCoordinates `json:"start_point"`
	EndPoint   commandCoordinates `json:"end_point"`
	Price      int64              `json:"price"`
	IssuedAt   time.Time          `json:"issued_at"`
}

type commandCoordinates struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type service interface {
	Create(context.Context, usecase.CreateTripInput) (domain.Trip, error)
}

type txManager interface {
	Do(context.Context, func(context.Context) error) error
}

type messageReader interface {
	FetchMessage(context.Context) (segmentkafka.Message, error)
	CommitMessages(context.Context, ...segmentkafka.Message) error
	Close() error
}

type messageWriter interface {
	WriteMessages(context.Context, ...segmentkafka.Message) error
	Close() error
}

type commandStore interface {
	Lock(context.Context, uuid.UUID) error
	IsProcessed(context.Context, uuid.UUID) (bool, error)
	Claim(context.Context, uuid.UUID, uuid.UUID) (bool, error)
}

type Consumer struct {
	reader    messageReader
	newReader func() messageReader
	dlq       messageWriter
	service   service
	txManager txManager
	commandDB commandStore
	logger    *slog.Logger
	metrics   *telemetry.KafkaMetrics
	mainTopic string
	dlqTopic  string
}

func New(
	brokers []string,
	topic string,
	dlqTopic string,
	group string,
	service service,
	txManager txManager,
	commandDB *commands.Store,
	logger *slog.Logger,
	metrics *telemetry.KafkaMetrics,
) *Consumer {
	newReader := func() messageReader {
		return segmentkafka.NewReader(segmentkafka.ReaderConfig{
			Brokers: brokers, Topic: topic, GroupID: group,
			MinBytes: 1, MaxBytes: 10e6,
		})
	}
	return &Consumer{
		reader:    newReader(),
		newReader: newReader,
		dlq: &segmentkafka.Writer{
			Addr: segmentkafka.TCP(brokers...), Topic: dlqTopic, Balancer: &segmentkafka.Hash{},
			RequiredAcks: segmentkafka.RequireAll, BatchSize: 1, MaxAttempts: 1,
			ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		},
		service:   service,
		txManager: txManager,
		commandDB: commandDB,
		logger:    logger,
		metrics:   metrics,
		mainTopic: topic,
		dlqTopic:  dlqTopic,
	}
}

func (c *Consumer) Close() error {
	readerErr := c.reader.Close()
	writerErr := c.dlq.Close()
	return errors.Join(readerErr, writerErr)
}

func (c *Consumer) Run(ctx, workCtx context.Context) {
	for ctx.Err() == nil {
		c.runReader(ctx, workCtx)
		if ctx.Err() != nil || c.newReader == nil {
			return
		}
		// Workers have joined. Rejoin using the group's committed offsets.
		if err := c.reader.Close(); err != nil {
			c.logError("ошибка закрытия Kafka reader", err)
		}
		c.reader = c.newReader()
		if !waitForBroker(ctx) {
			return
		}
	}
}

func waitForBroker(ctx context.Context) bool {
	select {
	case <-time.After(500 * time.Millisecond):
		return true
	case <-ctx.Done():
		return false
	}
}

func (c *Consumer) runReader(ctx, workCtx context.Context) {
	readCtx, stopReading := context.WithCancel(ctx)
	defer stopReading()
	partitions := make(map[int]chan segmentkafka.Message)
	var workers sync.WaitGroup
	defer func() {
		for _, queue := range partitions {
			close(queue)
		}
		workers.Wait()
	}()

	for {
		message, err := c.reader.FetchMessage(readCtx)
		if err != nil {
			if readCtx.Err() != nil {
				return
			}
			c.logError("ошибка чтения Kafka", err)
			if !waitForBroker(readCtx) {
				return
			}
			continue
		}

		queue, ok := partitions[message.Partition]
		if !ok {
			queue = make(chan segmentkafka.Message, 16)
			partitions[message.Partition] = queue
			workers.Add(1)
			go func(queue <-chan segmentkafka.Message) {
				defer workers.Done()
				for message := range queue {
					if readCtx.Err() != nil {
						return
					}
					if !c.handleMessage(workCtx, message) {
						stopReading()
						return
					}
				}
			}(queue)
		}
		select {
		case queue <- message:
		case <-readCtx.Done():
			return
		}
	}
}

func (c *Consumer) handleMessage(ctx context.Context, message segmentkafka.Message) bool {
	ctx, span := telemetry.StartKafkaConsume(ctx, message)
	defer span.End()
	workCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	processErr := c.process(workCtx, message)
	result := "ok"
	switch {
	case errors.Is(processErr, commands.ErrDuplicate):
		result = "duplicate"
	case processErr != nil:
		telemetry.RecordSpanError(span, processErr)
		dlqCtx, dlqCancel := context.WithTimeout(ctx, 2*time.Second)
		dlqErr := c.writeDLQ(dlqCtx, message, processErr)
		dlqCancel()
		if dlqErr != nil {
			telemetry.RecordSpanError(span, dlqErr)
			c.logDLQError(message, processErr, dlqErr)
			return false
		}
		result = "dlq"
		c.logDLQ(message, processErr)
	}
	commitCtx, commitCancel := context.WithTimeout(ctx, 2*time.Second)
	defer commitCancel()
	if err := c.reader.CommitMessages(commitCtx, message); err != nil {
		telemetry.RecordSpanError(span, err)
		c.logError("ошибка commit Kafka offset", err)
		return false
	}
	if c.metrics != nil {
		c.metrics.Consumed(commitCtx, result)
	}
	return true
}

func (c *Consumer) process(ctx context.Context, message segmentkafka.Message) error {
	if err := validateCommandPayload(message.Value); err != nil {
		return err
	}
	var command Command
	if err := json.Unmarshal(message.Value, &command); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	commandID, err := uuid.Parse(command.CommandID)
	if err != nil {
		return fmt.Errorf("invalid command_id: %w", err)
	}
	userID, err := uuid.Parse(command.UserID)
	if err != nil {
		return fmt.Errorf("invalid user_id: %w", err)
	}
	driverID, err := uuid.Parse(command.DriverID)
	if err != nil {
		return fmt.Errorf("invalid driver_id: %w", err)
	}
	if commandID == uuid.Nil {
		return errors.New("command_id must not be nil")
	}
	if command.IssuedAt.IsZero() {
		return errors.New("issued_at is required")
	}

	input := usecase.CreateTripInput{
		TripID: uuid.New(), UserID: userID, DriverID: driverID, Price: command.Price,
		StartPoint: domain.Coordinates(command.StartPoint), EndPoint: domain.Coordinates(command.EndPoint),
	}
	if err := input.Validate(); err != nil {
		return err
	}
	return c.txManager.Do(ctx, func(txCtx context.Context) error {
		if err := c.commandDB.Lock(txCtx, commandID); err != nil {
			return err
		}
		processed, err := c.commandDB.IsProcessed(txCtx, commandID)
		if err != nil {
			return err
		}
		if processed {
			return commands.ErrDuplicate
		}
		_, err = c.service.Create(txCtx, input)
		if err != nil {
			return err
		}
		claimed, err := c.commandDB.Claim(txCtx, commandID, input.TripID)
		if err != nil {
			return err
		}
		if !claimed {
			return commands.ErrDuplicate
		}
		return nil
	})
}

func validateCommandPayload(payload []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(payload, &raw); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	for _, field := range []string{"command_id", "user_id", "driver_id", "start_point", "end_point", "price", "issued_at"} {
		value, ok := raw[field]
		if !ok || string(value) == "null" {
			return fmt.Errorf("%s is required", field)
		}
	}
	for _, field := range []string{"start_point", "end_point"} {
		var point map[string]json.RawMessage
		if err := json.Unmarshal(raw[field], &point); err != nil {
			return fmt.Errorf("%s must be an object", field)
		}
		for _, coordinate := range []string{"latitude", "longitude"} {
			value, ok := point[coordinate]
			if !ok || string(value) == "null" {
				return fmt.Errorf("%s.%s is required", field, coordinate)
			}
		}
	}
	return nil
}

func (c *Consumer) writeDLQ(ctx context.Context, message segmentkafka.Message, cause error) error {
	headers := []segmentkafka.Header{
		{Key: "dlq.reason", Value: []byte("processing_error")},
		{Key: "dlq.error", Value: []byte(cause.Error())},
		{Key: "dlq.original_topic", Value: []byte(message.Topic)},
		{Key: "dlq.original_partition", Value: []byte(fmt.Sprint(message.Partition))},
		{Key: "dlq.original_offset", Value: []byte(fmt.Sprint(message.Offset))},
		{Key: "dlq.occurred_at", Value: []byte(time.Now().UTC().Format(time.RFC3339))},
	}
	return c.dlq.WriteMessages(ctx, segmentkafka.Message{
		Key: message.Key, Value: message.Value,
		Headers: append(append([]segmentkafka.Header(nil), message.Headers...), headers...),
	})
}

func (c *Consumer) logError(message string, err error) {
	if c.logger != nil {
		c.logger.Error(message, "topic", c.mainTopic, "dlq_topic", c.dlqTopic, "error", err)
	}
}

func (c *Consumer) logDLQ(message segmentkafka.Message, cause error) {
	if c.logger != nil {
		c.logger.Error("сообщение отправлено в DLQ", "topic", message.Topic, "partition", message.Partition, "offset", message.Offset, "reason", "processing_error", "error", cause)
	}
}

func (c *Consumer) logDLQError(message segmentkafka.Message, cause, dlqErr error) {
	if c.logger != nil {
		c.logger.Error("не удалось отправить сообщение в DLQ", "topic", message.Topic, "partition", message.Partition, "offset", message.Offset, "reason", "processing_error", "error", cause, "dlq_error", dlqErr)
	}
}
