package config

import (
	"fmt"
	"time"

	"github.com/ilyakaznacheev/cleanenv"
	"github.com/joho/godotenv"
)

type Config struct {
	HTTPAddr              string        `env:"HTTP_ADDR" env-required:"true"`
	LogLevel              string        `env:"LOG_LEVEL" env-required:"true"`
	ShutdownTimeout       time.Duration `env:"SHUTDOWN_TIMEOUT" env-required:"true"`
	HTTPReadTimeout       time.Duration `env:"HTTP_READ_TIMEOUT" env-required:"true"`
	HTTPReadHeaderTimeout time.Duration `env:"HTTP_READ_HEADER_TIMEOUT" env-required:"true"`
	HTTPWriteTimeout      time.Duration `env:"HTTP_WRITE_TIMEOUT" env-required:"true"`
	HTTPIdleTimeout       time.Duration `env:"HTTP_IDLE_TIMEOUT" env-required:"true"`

	DatabaseURL             string        `env:"DATABASE_URL" env-required:"true"`
	DatabaseMaxConns        int32         `env:"DATABASE_MAX_CONNS" env-required:"true"`
	DatabaseMinConns        int32         `env:"DATABASE_MIN_CONNS" env-required:"true"`
	DatabaseMaxConnLifetime time.Duration `env:"DATABASE_MAX_CONN_LIFETIME" env-required:"true"`
	DatabaseConnectTimeout  time.Duration `env:"DATABASE_CONNECT_TIMEOUT" env-required:"true"`
	DatabaseQueryTimeout    time.Duration `env:"DATABASE_QUERY_TIMEOUT" env-required:"true"`
	DatabaseRollbackTimeout time.Duration `env:"DATABASE_ROLLBACK_TIMEOUT" env-default:"5s"`

	OTELServiceName        string `env:"OTEL_SERVICE_NAME" env-required:"true"`
	OTELExporterEndpoint   string `env:"OTEL_EXPORTER_OTLP_ENDPOINT" env-required:"true"`
	OTELExporterProtocol   string `env:"OTEL_EXPORTER_OTLP_PROTOCOL" env-required:"true"`
	OTELResourceAttributes string `env:"OTEL_RESOURCE_ATTRIBUTES" env-required:"true"`
	OTELTracesSampler      string `env:"OTEL_TRACES_SAMPLER" env-required:"true"`

	PositionCheckInterval time.Duration `env:"POSITION_CHECK_INTERVAL" env-required:"true"`
	PositionStaleAfter    time.Duration `env:"POSITION_STALE_AFTER" env-required:"true"`
	PositionWorkers       int           `env:"POSITION_WORKERS" env-required:"true"`
	PositionQueueSize     int           `env:"POSITION_QUEUE_SIZE" env-required:"true"`
	PushHTTPURL           string        `env:"PUSH_HTTP_URL" env-required:"true"`
	PushRequestTimeout    time.Duration `env:"PUSH_REQUEST_TIMEOUT" env-required:"true"`
}

func Load() (*Config, error) {
	if err := godotenv.Load(".env"); err != nil {
		return nil, fmt.Errorf(".env file is required but could not be loaded: %w", err)
	}

	var cfg Config
	if err := cleanenv.ReadEnv(&cfg); err != nil {
		return nil, fmt.Errorf("failed to read config: %w", err)
	}

	return &cfg, nil
}
