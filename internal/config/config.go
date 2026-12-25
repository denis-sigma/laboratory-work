package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	HTTP                  HTTPConfig
	Database              DatabaseConfig
	LogLevel              string
	ShutdownTimeout       time.Duration
	GRPCAddr              string
	OTel                  OTelConfig
	PositionCheckInterval time.Duration
	PositionStaleAfter    time.Duration
	PositionWorkers       int
	PositionQueueSize     int
	PushGRPCAddr          string
	PushRequestTimeout    time.Duration
	BrokerBrokers         string
	TripEventsTopic       string
	TripCommandsTopic     string
	TripCommandsDLQTopic  string
	ConsumerGroup         string
}

type HTTPConfig struct {
	Addr              string
	ReadTimeout       time.Duration
	ReadHeaderTimeout time.Duration
	WriteTimeout      time.Duration
	IdleTimeout       time.Duration
}

type DatabaseConfig struct {
	URL             string
	MaxConns        int32
	MinConns        int32
	MaxConnLifetime time.Duration
	ConnectTimeout  time.Duration
	QueryTimeout    time.Duration
}

type OTelConfig struct {
	ServiceName string
	Endpoint    string
}

func Load() (Config, error) {
	var cfg Config
	var err error

	cfg.HTTP.Addr, err = requiredEnv("HTTP_ADDR")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.URL, err = requiredEnv("DATABASE_URL")
	if err != nil {
		return Config{}, err
	}

	cfg.LogLevel, err = requiredEnv("LOG_LEVEL")
	if err != nil {
		return Config{}, err
	}

	cfg.ShutdownTimeout, err = parseDurationEnv("SHUTDOWN_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.GRPCAddr, err = requiredEnv("GRPC_ADDR")
	if err != nil {
		return Config{}, err
	}

	cfg.OTel.ServiceName, err = requiredEnv("OTEL_SERVICE_NAME")
	if err != nil {
		return Config{}, err
	}

	cfg.OTel.Endpoint, err = requiredEnv("OTEL_EXPORTER_OTLP_ENDPOINT")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.MaxConns, err = parseInt32Env("DATABASE_MAX_CONNS")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.MinConns, err = parseInt32Env("DATABASE_MIN_CONNS")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.MaxConnLifetime, err = parseDurationEnv("DATABASE_MAX_CONN_LIFETIME")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.ConnectTimeout, err = parseDurationEnv("DATABASE_CONNECT_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.Database.QueryTimeout, err = parseDurationEnv("DATABASE_QUERY_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.HTTP.ReadTimeout, err = parseDurationEnv("HTTP_READ_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.HTTP.ReadHeaderTimeout, err = parseDurationEnv("HTTP_READ_HEADER_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.HTTP.WriteTimeout, err = parseDurationEnv("HTTP_WRITE_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.HTTP.IdleTimeout, err = parseDurationEnv("HTTP_IDLE_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.PositionCheckInterval, err = parseDurationEnv("POSITION_CHECK_INTERVAL")
	if err != nil {
		return Config{}, err
	}

	cfg.PositionStaleAfter, err = parseDurationEnv("POSITION_STALE_AFTER")
	if err != nil {
		return Config{}, err
	}

	cfg.PositionWorkers, err = parseIntEnv("POSITION_WORKERS")
	if err != nil {
		return Config{}, err
	}

	cfg.PositionQueueSize, err = parseIntEnv("POSITION_QUEUE_SIZE")
	if err != nil {
		return Config{}, err
	}

	cfg.PushRequestTimeout, err = parseDurationEnv("PUSH_REQUEST_TIMEOUT")
	if err != nil {
		return Config{}, err
	}

	cfg.PushGRPCAddr, err = requiredEnv("PUSH_GRPC_ADDR")
	if err != nil {
		return Config{}, err
	}

	cfg.BrokerBrokers, err = requiredEnv("BROKER_BROKERS")
	if err != nil {
		return Config{}, err
	}
	cfg.TripEventsTopic, err = requiredEnv("TRIP_EVENTS_TOPIC")
	if err != nil {
		return Config{}, err
	}
	cfg.TripCommandsTopic, err = requiredEnv("TRIP_COMMANDS_TOPIC")
	if err != nil {
		return Config{}, err
	}
	cfg.TripCommandsDLQTopic, err = requiredEnv("TRIP_COMMANDS_DLQ_TOPIC")
	if err != nil {
		return Config{}, err
	}
	cfg.ConsumerGroup, err = requiredEnv("CONSUMER_GROUP")
	if err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func parseIntEnv(name string) (int, error) {
	value, err := requiredEnv(name)
	if err != nil {
		return 0, err
	}

	number, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("неверное целое число в %s: %w", name, err)
	}
	if number <= 0 {
		return 0, fmt.Errorf("число в %s должно быть больше нуля", name)
	}

	return number, nil
}

func requiredEnv(name string) (string, error) {
	value, exists := os.LookupEnv(name)
	if !exists || value == "" {
		return "", fmt.Errorf("требуемая переменная окружения %s не установлена", name)
	}

	return value, nil
}

func parseDurationEnv(name string) (time.Duration, error) {
	value, err := requiredEnv(name)
	if err != nil {
		return 0, err
	}

	duration, err := time.ParseDuration(value)
	if err != nil {
		return 0, fmt.Errorf("неверная продолжительность в %s: %w", name, err)
	}
	if duration <= 0 {
		return 0, fmt.Errorf("продолжительность в %s должна быть больше нуля", name)
	}

	return duration, nil
}

func parseInt32Env(name string) (int32, error) {
	value, err := requiredEnv(name)
	if err != nil {
		return 0, err
	}

	number, err := strconv.ParseInt(value, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("неверное целое число в %s: %w", name, err)
	}

	return int32(number), nil
}
