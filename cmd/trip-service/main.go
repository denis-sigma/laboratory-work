package main

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"google.golang.org/grpc"

	"github.com/denis-sigma/laboratory-work/internal/config"
	"github.com/denis-sigma/laboratory-work/internal/container"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("загрузка конфигурации: %v", err)
	}

	ctx := context.Background()
	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		log.Fatalf("gRPC сервер не запустился: %v", err)
	}
	httpListener, err := net.Listen("tcp", cfg.HTTP.Addr)
	if err != nil {
		_ = grpcListener.Close()
		log.Fatalf("HTTP сервер не запустился: %v", err)
	}

	app, err := container.New(ctx, cfg)
	if err != nil {
		log.Fatalf("сборка приложения: %v", err)
	}
	app.Logger.Info("HTTP сервер запускается", "addr", cfg.HTTP.Addr)

	server := &http.Server{
		Addr:              cfg.HTTP.Addr,
		Handler:           app.Handler,
		ReadTimeout:       cfg.HTTP.ReadTimeout,
		ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
		WriteTimeout:      cfg.HTTP.WriteTimeout,
		IdleTimeout:       cfg.HTTP.IdleTimeout,
	}

	serveErrors := make(chan error, 2)
	go func() {
		if err := app.GRPCServer.Serve(grpcListener); err != nil && err != grpc.ErrServerStopped {
			serveErrors <- err
		}
	}()

	app.Logger.Info("подключились к БД")

	app.Logger.Info("HTTP сервер слушает", "addr", cfg.HTTP.Addr)

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	go func() {
		if err := server.Serve(httpListener); err != nil &&
			err != http.ErrServerClosed {
			serveErrors <- err
		}
	}()

	select {
	case <-stop:
		app.Logger.Info("получен сигнал остановки")
	case err := <-serveErrors:
		app.Logger.Error("ошибка сервера", "error", err)
	}

	shutdownCtx, cancel := context.WithTimeout(
		context.Background(),
		cfg.ShutdownTimeout,
	)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		shutdown(shutdownCtx, server, app)
	}()
	select {
	case <-stopped:
		app.Logger.Info("сервис остановлен")
	case <-shutdownCtx.Done():
		app.Logger.Error("превышен общий таймаут остановки сервиса", "error", shutdownCtx.Err())
	}
}

func shutdown(ctx context.Context, server *http.Server, app *container.Container) {
	app.ClosePositionStreams()
	var servers sync.WaitGroup
	servers.Go(func() {
		if err := server.Shutdown(ctx); err != nil {
			app.Logger.Error("ошибка остановки HTTP-сервера", "error", err)
		}
	})
	servers.Go(app.GRPCServer.GracefulStop)
	servers.Wait()

	app.StopBackground(ctx)
	if err := app.PushClose(); err != nil {
		app.Logger.Error("ошибка закрытия Push gRPC клиента", "error", err)
	}
	if err := app.EventsClose(); err != nil {
		app.Logger.Error("ошибка закрытия Kafka producer", "error", err)
	}
	app.Pool.Close()
	if err := app.MeterShutdown(ctx); err != nil {
		app.Logger.Error("ошибка остановки OpenTelemetry metrics", "error", err)
	}
	if err := app.TracerShutdown(ctx); err != nil {
		app.Logger.Error("ошибка остановки OpenTelemetry", "error", err)
	}
}
