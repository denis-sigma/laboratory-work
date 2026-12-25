//go:build integration

package tripcommands

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	segmentkafka "github.com/segmentio/kafka-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"

	"github.com/denis-sigma/laboratory-work/internal/config"
	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
	postgres "github.com/denis-sigma/laboratory-work/internal/infra/postgres"
	"github.com/denis-sigma/laboratory-work/internal/infra/postgres/transaction"
	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
	"github.com/denis-sigma/laboratory-work/internal/repository/commands"
	repositorytrip "github.com/denis-sigma/laboratory-work/internal/repository/trip"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
)

func TestConsumerKafkaToPostgres(t *testing.T) {
	databaseURL, brokerAddrs := os.Getenv("DATABASE_URL"), os.Getenv("BROKER_BROKERS")
	commandsTopic, dlqTopic := os.Getenv("TRIP_COMMANDS_TOPIC"), os.Getenv("TRIP_COMMANDS_DLQ_TOPIC")
	if databaseURL == "" || brokerAddrs == "" || commandsTopic == "" || dlqTopic == "" {
		t.Skip("integration environment is not configured")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	recorder := recordKafkaTrace(t, ctx)

	const queryTimeout = 3 * time.Second
	pool, err := postgres.NewPool(ctx, config.DatabaseConfig{
		URL: databaseURL, MaxConns: 4, MaxConnLifetime: time.Minute, ConnectTimeout: queryTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)

	txManager := transaction.NewTxManager(pool)
	repository := repositorytrip.NewPostgresTripRepository(pool, queryTimeout)
	commandDB := commands.NewStore(pool)
	service := usecase.NewService(repository, txManager, nil)
	suffix := ".it-" + uuid.NewString()
	topic, dlq := commandsTopic+suffix, dlqTopic+suffix
	brokers := strings.Split(brokerAddrs, ",")
	addr := segmentkafka.TCP(brokers...)
	client := &segmentkafka.Client{Addr: addr}
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		result, err := client.DeleteTopics(cleanupCtx, &segmentkafka.DeleteTopicsRequest{Topics: []string{topic, dlq}})
		if err != nil {
			t.Errorf("delete Kafka test topics: %v", err)
			return
		}
		for name, err := range result.Errors {
			if err != nil && !errors.Is(err, segmentkafka.UnknownTopicOrPartition) {
				t.Errorf("delete Kafka test topic %s: %v", name, err)
			}
		}
	})
	created, err := client.CreateTopics(ctx, &segmentkafka.CreateTopicsRequest{Topics: []segmentkafka.TopicConfig{
		{Topic: topic, NumPartitions: 1, ReplicationFactor: 1},
		{Topic: dlq, NumPartitions: 1, ReplicationFactor: 1},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for name, err := range created.Errors {
		if err != nil {
			t.Fatalf("create Kafka test topic %s: %v", name, err)
		}
	}
	commandID, userID, driverID := uuid.New(), uuid.New(), uuid.New()
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cleanupCancel()
		if _, err := pool.Exec(cleanupCtx, "DELETE FROM trips WHERE driver_id = $1", driverID); err != nil {
			t.Errorf("delete test trip: %v", err)
		}
	})
	consumer := New(brokers, topic, dlq, "trip-service"+suffix, service, txManager, commandDB, nil, nil)

	runCtx, stop := context.WithCancel(ctx)
	runDone := make(chan struct{})
	go func() {
		defer close(runDone)
		consumer.Run(runCtx, ctx)
	}()

	writer := &segmentkafka.Writer{
		Addr: addr, Topic: topic, RequiredAcks: segmentkafka.RequireAll, BatchSize: 1,
	}
	t.Cleanup(func() {
		stop()
		<-runDone
		if err := errors.Join(consumer.Close(), writer.Close()); err != nil {
			t.Errorf("close Kafka test clients: %v", err)
		}
	})

	payload, err := json.Marshal(Command{
		CommandID: commandID.String(),
		UserID:    userID.String(),
		DriverID:  driverID.String(),
		StartPoint: commandCoordinates{
			Latitude:  59.9398,
			Longitude: 30.3146,
		},
		EndPoint: commandCoordinates{
			Latitude:  59.929,
			Longitude: 30.3626,
		},
		Price:    1450,
		IssuedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := telemetry.PublishKafka(ctx, writer, topic, segmentkafka.Message{
		Key: []byte(driverID.String()), Value: payload,
		Headers: []segmentkafka.Header{{Key: testContentType, Value: []byte("application/json")}},
	}); err != nil {
		t.Fatal(err)
	}

	var tripID uuid.UUID
	pollCtx, stopPolling := context.WithTimeout(ctx, 15*time.Second)
	defer stopPolling()
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	for {
		err := pool.QueryRow(pollCtx, `
			SELECT pc.trip_id
			FROM processed_commands pc
			JOIN trips t ON t.id = pc.trip_id
			WHERE pc.command_id = $1 AND t.user_id = $2 AND t.driver_id = $3 AND t.price = $4 AND t.status = $5`,
			commandID, userID, driverID, int64(1450), domain.TripStatusActive).Scan(&tripID)
		if err == nil && tripID != uuid.Nil {
			break
		}
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			t.Fatalf("read processed command and trip: %v", err)
		}
		select {
		case <-pollCtx.Done():
			t.Fatalf("processed command and trip did not appear: %v", err)
		case <-ticker.C:
		}
	}
	for {
		if id, ok := kafkaTraceChain(recorder.Ended()); ok {
			t.Logf("Kafka publish → consume → PostgreSQL trace_id=%s", id)
			return
		}
		select {
		case <-pollCtx.Done():
			t.Fatal("Kafka publish, consume and PostgreSQL spans were not linked")
		case <-ticker.C:
		}
	}
}

func recordKafkaTrace(t *testing.T, ctx context.Context) *tracetest.SpanRecorder {
	t.Helper()
	recorder := tracetest.NewSpanRecorder()
	opts := []sdktrace.TracerProviderOption{sdktrace.WithSpanProcessor(recorder)}
	if os.Getenv("TRIPGO_TEST_EXPORT_TRACES") == "1" {
		exporter, err := otlptracehttp.New(ctx)
		if err != nil {
			t.Fatal(err)
		}
		opts = append(opts, sdktrace.WithBatcher(exporter),
			sdktrace.WithResource(resource.Environment()))
	}
	previous := otel.GetTracerProvider()
	provider := sdktrace.NewTracerProvider(opts...)
	otel.SetTracerProvider(provider)
	t.Cleanup(func() {
		otel.SetTracerProvider(previous)
		closeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := provider.Shutdown(closeCtx); err != nil {
			t.Errorf("close trace provider: %v", err)
		}
	})
	return recorder
}

func kafkaTraceChain(spans []sdktrace.ReadOnlySpan) (trace.TraceID, bool) {
	var publish, consume sdktrace.ReadOnlySpan
	for _, span := range spans {
		switch span.Name() {
		case "publish":
			publish = span
		case "consume":
			consume = span
		}
	}
	if publish == nil || consume == nil ||
		consume.Parent().SpanID() != publish.SpanContext().SpanID() || !consume.Parent().IsRemote() {
		return trace.TraceID{}, false
	}
	traceID := publish.SpanContext().TraceID()
	for _, span := range spans {
		if span.Name() == "INSERT" && span.InstrumentationScope().Name == "github.com/exaring/otelpgx" &&
			span.SpanContext().TraceID() == traceID && span.Parent().SpanID() == consume.SpanContext().SpanID() {
			return traceID, true
		}
	}
	return trace.TraceID{}, false
}
