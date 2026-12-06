package container

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	"google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/reflection"

	"github.com/denis-sigma/laboratory-work/internal/config"
	tripcommands "github.com/denis-sigma/laboratory-work/internal/consumer/tripcommands"
	pushgateway "github.com/denis-sigma/laboratory-work/internal/gateway/push"
	api "github.com/denis-sigma/laboratory-work/internal/generated"
	tripv1 "github.com/denis-sigma/laboratory-work/internal/generated/trip/v1"
	grpcmiddleware "github.com/denis-sigma/laboratory-work/internal/grpc/middleware"
	tripgrpc "github.com/denis-sigma/laboratory-work/internal/grpc/trip"
	"github.com/denis-sigma/laboratory-work/internal/grpc/trip/watchpositions"
	eventkafka "github.com/denis-sigma/laboratory-work/internal/infra/kafka"
	postgres "github.com/denis-sigma/laboratory-work/internal/infra/postgres"
	transaction "github.com/denis-sigma/laboratory-work/internal/infra/postgres/transaction"
	"github.com/denis-sigma/laboratory-work/internal/infra/telemetry"
	commandrepo "github.com/denis-sigma/laboratory-work/internal/repository/commands"
	repositorytrip "github.com/denis-sigma/laboratory-work/internal/repository/trip"
	httptransport "github.com/denis-sigma/laboratory-work/internal/transport/http"
	middleware "github.com/denis-sigma/laboratory-work/internal/transport/http/middleware"
	usecase "github.com/denis-sigma/laboratory-work/internal/usecase/trip"
	positions "github.com/denis-sigma/laboratory-work/internal/worker/positions"
)

type Container struct {
	Pool                 *pgxpool.Pool
	Handler              http.Handler
	GRPCServer           *grpc.Server
	Logger               *slog.Logger
	TracerShutdown       func(context.Context) error
	MeterShutdown        func(context.Context) error
	StopBackground       func(context.Context)
	PushClose            func() error
	EventsClose          func() error
	ClosePositionStreams func()
}

func New(ctx context.Context, cfg config.Config) (*Container, error) {
	logger, err := telemetry.NewLogger(cfg.LogLevel)
	if err != nil {
		return nil, err
	}

	tracerShutdown, err := telemetry.InitTracer(
		ctx,
		cfg.OTel.ServiceName,
		cfg.OTel.Endpoint,
	)
	if err != nil {
		return nil, err
	}

	meterShutdown, err := telemetry.InitMeter(
		ctx,
		cfg.OTel.ServiceName,
		cfg.OTel.Endpoint,
	)
	if err != nil {
		_ = tracerShutdown(ctx)
		return nil, err
	}

	pool, err := postgres.NewPool(ctx, cfg.Database)
	if err != nil {
		return nil, err
	}

	txManager := transaction.NewTxManager(pool)

	tripMetrics, err := telemetry.NewTripMetrics()
	if err != nil {
		pool.Close()
		return nil, err
	}
	contextLogger := telemetry.NewContextLogger(logger)
	kafkaMetrics, err := telemetry.NewKafkaMetrics()
	if err != nil {
		pool.Close()
		return nil, err
	}
	eventProducer := eventkafka.NewProducer(cfg.BrokerBrokers, cfg.TripEventsTopic, kafkaMetrics)

	tripRepository := repositorytrip.NewPostgresTripRepository(
		pool,
		cfg.Database.QueryTimeout,
	)

	positionHub := watchpositions.NewHub(16)
	tripService := usecase.NewService(
		tripRepository,
		txManager,
		tripMetrics,
		contextLogger,
		eventProducer,
		positionHub,
	)

	positionQueue := positions.NewQueue(cfg.PositionQueueSize)
	pushClient, err := pushgateway.NewGRPCClient(cfg.PushGRPCAddr, cfg.PushRequestTimeout, logger)
	if err != nil {
		pool.Close()
		return nil, err
	}
	positionMetrics, err := telemetry.NewPositionMetrics()
	if err != nil {
		_ = pushClient.Close()
		_ = eventProducer.Close()
		pool.Close()
		return nil, err
	}
	positionPool := positions.NewPool(positionQueue, pushClient, cfg.PositionWorkers, cfg.PushRequestTimeout, logger, positionMetrics)
	positionScanner := positions.NewScanner(tripService, positionQueue, cfg.PositionCheckInterval, cfg.PositionStaleAfter, logger, positionMetrics)
	commandConsumer := tripcommands.New(
		strings.Split(cfg.BrokerBrokers, ","), cfg.TripCommandsTopic,
		cfg.TripCommandsDLQTopic, cfg.ConsumerGroup, tripService, txManager,
		commandrepo.NewStore(pool), logger, kafkaMetrics,
	)
	scannerCtx, cancelScanner := context.WithCancel(ctx)
	consumerCtx, cancelConsumer := context.WithCancel(ctx)
	consumerWorkCtx, cancelConsumerWork := context.WithCancel(ctx)
	var backgroundGroup sync.WaitGroup
	backgroundGroup.Add(3)
	go func() {
		defer backgroundGroup.Done()
		positionScanner.Run(scannerCtx)
	}()
	go func() {
		defer backgroundGroup.Done()
		commandConsumer.Run(consumerCtx, consumerWorkCtx)
	}()
	go func() {
		defer backgroundGroup.Done()
		eventkafka.ObserveGroupLag(consumerCtx, strings.Split(cfg.BrokerBrokers, ","), cfg.TripCommandsTopic, cfg.ConsumerGroup, kafkaMetrics, logger)
	}()
	positionPool.Start(ctx)

	handler := httptransport.NewHandler(
		pool,
		cfg.Database.QueryTimeout,
		tripService,
		positionScanner,
	)

	httpHandler := api.HandlerWithOptions(
		handler,
		api.ChiServerOptions{
			ErrorHandlerFunc: httptransport.OpenAPIErrorHandler,
		},
	)

	metricsMiddleware, err := middleware.Metrics()
	if err != nil {
		cancelScanner()
		cancelConsumer()
		cancelConsumerWork()
		backgroundGroup.Wait()
		_ = commandConsumer.Close()
		positionPool.Stop(context.Background())
		_ = meterShutdown(ctx)
		_ = tracerShutdown(ctx)
		pool.Close()
		return nil, err
	}

	metricsHandler := metricsMiddleware(httpHandler)
	loggedHandler := middleware.Logging(logger)(metricsHandler)

	tracedHandler := otelhttp.NewHandler(
		loggedHandler,
		"trip-service",
		otelhttp.WithSpanNameFormatter(func(
			_ string,
			r *http.Request,
		) string {
			return r.Method + " " + httptransport.RoutePattern(r.URL.Path)
		}),
	)

	recoveredHandler := middleware.Recover(logger)(tracedHandler)
	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(
			grpcmiddleware.Tracing(),
			grpcmiddleware.Metrics(),
			grpcmiddleware.Logging(logger),
			grpcmiddleware.Recovery(logger),
		),
		grpc.ChainStreamInterceptor(
			grpcmiddleware.StreamTracing(),
			grpcmiddleware.StreamMetrics(),
			grpcmiddleware.StreamLogging(logger),
			grpcmiddleware.StreamRecovery(logger),
		),
	)
	healthServer := health.NewServer()
	healthServer.SetServingStatus(tripv1.TripService_ServiceDesc.ServiceName, grpc_health_v1.HealthCheckResponse_SERVING) //nolint:forbidigo // required by generated gRPC API.
	grpc_health_v1.RegisterHealthServer(grpcServer, healthServer)                                                         //nolint:forbidigo // required by generated gRPC API.
	tripServer := tripgrpc.NewServer(tripService, positionScanner)
	tripServer.SetPositionHub(positionHub)
	tripv1.RegisterTripServiceServer(grpcServer, tripServer)
	reflection.Register(grpcServer)

	return &Container{
		Pool:                 pool,
		Handler:              recoveredHandler,
		GRPCServer:           grpcServer,
		Logger:               logger,
		TracerShutdown:       tracerShutdown,
		MeterShutdown:        meterShutdown,
		PushClose:            pushClient.Close,
		EventsClose:          eventProducer.Close,
		ClosePositionStreams: positionHub.Close,
		StopBackground: func(shutdownCtx context.Context) {
			stopDeadline := context.AfterFunc(shutdownCtx, cancelConsumerWork)
			defer stopDeadline()
			defer cancelConsumerWork()
			cancelScanner()
			cancelConsumer()
			backgroundGroup.Wait()
			positionPool.Stop(shutdownCtx)
			if err := commandConsumer.Close(); err != nil {
				logger.Error("ошибка закрытия Kafka consumer", "error", err)
			}
		},
	}, nil
}
