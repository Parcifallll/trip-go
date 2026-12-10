package container

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/grpc"

	"github.com/Parcifallll/trip-go/internal/config"
	"github.com/Parcifallll/trip-go/internal/consumer/tripcommands"
	"github.com/Parcifallll/trip-go/internal/gateway/push"
	"github.com/Parcifallll/trip-go/internal/grpc/interceptor"
	grpcserver "github.com/Parcifallll/trip-go/internal/grpc/server"
	grpccreatetrip "github.com/Parcifallll/trip-go/internal/grpc/trip/create"
	grpcfinishtrip "github.com/Parcifallll/trip-go/internal/grpc/trip/finish"
	grpcgettrip "github.com/Parcifallll/trip-go/internal/grpc/trip/get"
	grpcaddposition "github.com/Parcifallll/trip-go/internal/grpc/tripposition/add"
	grpclistpositions "github.com/Parcifallll/trip-go/internal/grpc/tripposition/list"
	grpcwatchpositions "github.com/Parcifallll/trip-go/internal/grpc/tripposition/watch"
	"github.com/Parcifallll/trip-go/internal/http/health"
	"github.com/Parcifallll/trip-go/internal/http/server"
	createhandler "github.com/Parcifallll/trip-go/internal/http/trip/create"
	finishhandler "github.com/Parcifallll/trip-go/internal/http/trip/finish"
	gethandler "github.com/Parcifallll/trip-go/internal/http/trip/get"
	trippositioncreate "github.com/Parcifallll/trip-go/internal/http/tripposition/create"
	trippositionlist "github.com/Parcifallll/trip-go/internal/http/tripposition/list"
	"github.com/Parcifallll/trip-go/internal/infra/kafka"
	"github.com/Parcifallll/trip-go/internal/infra/postgres"
	"github.com/Parcifallll/trip-go/internal/infra/postgres/transaction"
	"github.com/Parcifallll/trip-go/internal/infra/telemetry"
	"github.com/Parcifallll/trip-go/internal/publisher/tripevents"
	commandrepo "github.com/Parcifallll/trip-go/internal/repository/command"
	positionrepo "github.com/Parcifallll/trip-go/internal/repository/position"
	triprepo "github.com/Parcifallll/trip-go/internal/repository/trip"
	createpositionusecase "github.com/Parcifallll/trip-go/internal/usecase/position/create"
	listpositionusecase "github.com/Parcifallll/trip-go/internal/usecase/position/list"
	createusecase "github.com/Parcifallll/trip-go/internal/usecase/trip/create"
	createfromcommandusecase "github.com/Parcifallll/trip-go/internal/usecase/trip/createfromcommand"
	finishusecase "github.com/Parcifallll/trip-go/internal/usecase/trip/finish"
	getusecase "github.com/Parcifallll/trip-go/internal/usecase/trip/get"
	"github.com/Parcifallll/trip-go/internal/watch"
	"github.com/Parcifallll/trip-go/internal/worker/positions"
)

type Container struct {
	cfg       *config.Config
	logger    *slog.Logger
	telemetry *telemetry.Telemetry
	pool      *pgxpool.Pool
	push      *push.Gateway
	producer  *kafka.Producer
	consumer  *kafka.Consumer
	positions *positions.Component
	server    *server.Server
	grpc      *grpcserver.Server
	watchHub  *watch.Hub

	consumerStop context.CancelFunc
	consumerDone chan struct{}
}

func New(ctx context.Context, cfg *config.Config) (*Container, error) {
	tel, err := telemetry.Init(ctx, telemetry.Config{
		ServiceName:  cfg.OTELServiceName,
		LogLevel:     cfg.LogLevel,
		OTLPProtocol: cfg.OTELExporterProtocol,
	})
	if err != nil {
		return nil, fmt.Errorf("init telemetry: %w", err)
	}

	c, err := build(ctx, cfg, tel)
	if err != nil {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.ShutdownTimeout)
		defer cancel()
		_ = tel.Shutdown(shutdownCtx)
		return nil, err
	}

	return c, nil
}

func build(ctx context.Context, cfg *config.Config, tel *telemetry.Telemetry) (*Container, error) {
	logger := tel.Logger()

	queryTracer, err := postgres.NewQueryTracer(tel.TracerProvider(), tel.MeterProvider())
	if err != nil {
		return nil, fmt.Errorf("create query tracer: %w", err)
	}

	pool, err := postgres.NewPool(ctx, postgres.Config{
		URL:             cfg.DatabaseURL,
		MaxConns:        cfg.DatabaseMaxConns,
		MinConns:        cfg.DatabaseMinConns,
		MaxConnLifetime: cfg.DatabaseMaxConnLifetime,
		ConnectTimeout:  cfg.DatabaseConnectTimeout,
	}, queryTracer)
	if err != nil {
		return nil, fmt.Errorf("create postgres pool: %w", err)
	}

	txManager := transaction.NewManager(pool, cfg.DatabaseRollbackTimeout)
	tripRepo := triprepo.New(pool, cfg.DatabaseQueryTimeout)
	historyRepo := triprepo.NewHistory(pool, cfg.DatabaseQueryTimeout)
	positionRepo := positionrepo.New(pool, cfg.DatabaseQueryTimeout)

	var closers []func()

	closeAll := func() {
		for i := len(closers) - 1; i >= 0; i-- {
			closers[i]()
		}
	}

	closers = append(closers, pool.Close)

	tripMetrics, err := telemetry.NewTripMetrics(tel.MeterProvider(), tripRepo)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create trip metrics: %w", err)
	}

	positionMetrics, err := telemetry.NewPositionMetrics(tel.MeterProvider())
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create position metrics: %w", err)
	}

	messagingMetrics, err := telemetry.NewMessagingMetrics(tel.MeterProvider())
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create messaging metrics: %w", err)
	}

	watchMetrics, err := telemetry.NewWatchMetrics(tel.MeterProvider())
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create watch metrics: %w", err)
	}

	watchHub, err := watch.New(cfg.PositionStreamBuffer, watchMetrics)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create watch hub: %w", err)
	}

	if err := watchMetrics.ObserveSubscribers(watchHub.Subscribers); err != nil {
		closeAll()
		return nil, fmt.Errorf("observe position streams: %w", err)
	}

	rpcMetrics, err := telemetry.NewRPCMetrics(tel.MeterProvider())
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create rpc metrics: %w", err)
	}

	pushGateway, err := push.New(push.Config{
		Addr:    cfg.PushGRPCAddr,
		Timeout: cfg.PushRequestTimeout,
	}, tel.Tracer(), rpcMetrics)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create push gateway: %w", err)
	}

	closers = append(closers, func() { _ = pushGateway.Close() })

	producer, err := kafka.NewProducer(kafka.ProducerConfig{
		Brokers:        cfg.BrokerBrokers,
		PublishTimeout: cfg.BrokerPublishTimeout,
	}, tel.Tracer(), messagingMetrics)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create kafka producer: %w", err)
	}

	closers = append(closers, producer.Close)

	positionsWorker, err := positions.New(
		positions.Config{
			CheckInterval: cfg.PositionCheckInterval,
			StaleAfter:    cfg.PositionStaleAfter,
			Workers:       cfg.PositionWorkers,
			QueueSize:     cfg.PositionQueueSize,
			PushTimeout:   cfg.PushRequestTimeout,
		},
		tripRepo,
		pushGateway,
		positionMetrics,
		tel.Tracer(),
		logger,
	)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create positions worker: %w", err)
	}

	if err := positionMetrics.ObservePool(positionsWorker.QueueSize, positionsWorker.ActiveWorkers); err != nil {
		closeAll()
		return nil, fmt.Errorf("observe positions pool: %w", err)
	}

	eventsPublisher := tripevents.New(producer, messagingMetrics, cfg.TripEventsTopic, uuid.New, time.Now)

	createUC := createusecase.New(tripRepo, historyRepo, txManager, tripMetrics, logger, time.Now, uuid.New)
	getUC := getusecase.New(tripRepo)
	finishUC := finishusecase.New(tripRepo, historyRepo, txManager, tripMetrics, eventsPublisher, watchHub, logger, time.Now)
	createPositionUC := createpositionusecase.New(tripRepo, positionRepo, txManager, positionsWorker, watchHub, positionMetrics, time.Now)
	listPositionsUC := listpositionusecase.New(tripRepo, positionRepo)
	createFromCommandUC := createfromcommandusecase.New(createUC, commandrepo.New(pool, cfg.DatabaseQueryTimeout), txManager)

	commandsHandler := tripcommands.New(
		createFromCommandUC, producer, messagingMetrics, cfg.TripCommandsDLQTopic, logger, time.Now,
	)

	consumer, err := kafka.NewConsumer(kafka.ConsumerConfig{
		Brokers:       cfg.BrokerBrokers,
		Group:         cfg.ConsumerGroup,
		Topics:        []string{cfg.TripCommandsTopic},
		HandleTimeout: cfg.ConsumerHandleTimeout,
	}, commandsHandler, tel.Tracer(), logger)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create kafka consumer: %w", err)
	}

	closers = append(closers, consumer.Close)

	if err := messagingMetrics.ObserveLag(consumer.Lag); err != nil {
		closeAll()
		return nil, fmt.Errorf("observe consumer lag: %w", err)
	}

	srv, err := server.New(
		server.Config{
			Addr:              cfg.HTTPAddr,
			ReadTimeout:       cfg.HTTPReadTimeout,
			ReadHeaderTimeout: cfg.HTTPReadHeaderTimeout,
			WriteTimeout:      cfg.HTTPWriteTimeout,
			IdleTimeout:       cfg.HTTPIdleTimeout,
		},
		server.Handlers{
			CreateTrip:     createhandler.New(createUC, logger),
			GetTrip:        gethandler.New(getUC, logger),
			FinishTrip:     finishhandler.New(finishUC, logger),
			Health:         health.New(pool, cfg.DatabaseQueryTimeout),
			CreatePosition: trippositioncreate.New(createPositionUC, logger),
			ListPositions:  trippositionlist.New(listPositionsUC, logger),
		},
		logger,
		tel.Tracer(),
		tel.Meter(),
	)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create http server: %w", err)
	}

	grpcSrv, err := grpcserver.New(
		grpcserver.Config{Addr: cfg.GRPCAddr},
		grpcserver.NewTripService(
			grpccreatetrip.New(createUC),
			grpcgettrip.New(getUC),
			grpcfinishtrip.New(finishUC),
			grpcaddposition.New(createPositionUC),
			grpclistpositions.New(listPositionsUC),
			grpcwatchpositions.New(getUC, watchHub),
		),
		logger,
		grpcserver.Interceptors{
			Unary: []grpc.UnaryServerInterceptor{
				interceptor.Tracing(tel.Tracer()),
				interceptor.Logging(logger),
				interceptor.Metrics(rpcMetrics),
				interceptor.Recover(logger),
			},
			Stream: []grpc.StreamServerInterceptor{
				interceptor.StreamTracing(tel.Tracer()),
				interceptor.StreamLogging(logger),
				interceptor.StreamMetrics(rpcMetrics),
				interceptor.StreamRecover(logger),
			},
		},
	)
	if err != nil {
		closeAll()
		return nil, fmt.Errorf("create grpc server: %w", err)
	}

	return &Container{
		cfg:       cfg,
		logger:    logger,
		telemetry: tel,
		pool:      pool,
		push:      pushGateway,
		producer:  producer,
		consumer:  consumer,
		positions: positionsWorker,
		server:    srv,
		grpc:      grpcSrv,
		watchHub:  watchHub,
	}, nil
}

func (c *Container) Run(ctx context.Context) error {
	c.positions.Start(ctx)

	consumerCtx, stopConsumer := context.WithCancel(context.WithoutCancel(ctx))
	c.consumerStop = stopConsumer
	c.consumerDone = make(chan struct{})

	go func() {
		defer close(c.consumerDone)

		if err := c.consumer.Run(consumerCtx); err != nil {
			c.logger.ErrorContext(ctx, "kafka consumer stopped with an error", slog.Any("error", err))
		}
	}()

	serverErr := make(chan error, 2)

	go func() {
		c.logger.InfoContext(ctx, "http server starting", slog.String("addr", c.cfg.HTTPAddr))
		if err := c.server.Start(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("http server: %w", err)
		}
	}()

	go func() {
		if err := c.grpc.Start(); err != nil {
			serverErr <- fmt.Errorf("grpc server: %w", err)
		}
	}()

	var runErr error

	select {
	case <-ctx.Done():
		c.logger.InfoContext(ctx, "shutdown signal received")
	case err := <-serverErr:
		runErr = err
		c.logger.ErrorContext(ctx, "server failed", slog.Any("error", err))
	}

	return errors.Join(runErr, c.shutdown(ctx))
}

func (c *Container) shutdown(ctx context.Context) error {
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), c.cfg.ShutdownTimeout)
	defer cancel()

	var errs []error

	if err := c.server.Shutdown(shutdownCtx); err != nil {
		c.logger.WarnContext(shutdownCtx, "graceful shutdown timed out, forcing exit", slog.Any("error", err))
		errs = append(errs, fmt.Errorf("shutdown http server: %w", err))
		if closeErr := c.server.Close(); closeErr != nil {
			errs = append(errs, fmt.Errorf("close http server: %w", closeErr))
		}
	}

	c.watchHub.Close()

	if err := c.grpc.Shutdown(shutdownCtx); err != nil {
		c.logger.WarnContext(shutdownCtx, "grpc graceful stop timed out, forced stop", slog.Any("error", err))
		errs = append(errs, fmt.Errorf("shutdown grpc server: %w", err))
	}

	if c.consumerStop != nil {
		c.consumerStop()

		select {
		case <-c.consumerDone:
		case <-shutdownCtx.Done():
			errs = append(errs, fmt.Errorf("stop kafka consumer: %w", shutdownCtx.Err()))
		}
	}

	c.consumer.Close()

	if err := c.positions.Shutdown(shutdownCtx); err != nil {
		errs = append(errs, fmt.Errorf("shutdown positions worker: %w", err))
	}

	c.producer.Close()

	if err := c.push.Close(); err != nil {
		errs = append(errs, fmt.Errorf("close push gateway: %w", err))
	}

	poolClosed := make(chan struct{})

	go func() {
		c.pool.Close()
		close(poolClosed)
	}()

	select {
	case <-poolClosed:
	case <-shutdownCtx.Done():
		c.logger.WarnContext(shutdownCtx, "closing database pool timed out", slog.Any("error", shutdownCtx.Err()))
		errs = append(errs, fmt.Errorf("close database pool: %w", shutdownCtx.Err()))
	}
	c.logger.InfoContext(shutdownCtx, "service stopped")

	if err := c.telemetry.Shutdown(shutdownCtx); err != nil {
		errs = append(errs, fmt.Errorf("shutdown telemetry: %w", err))
	}

	return errors.Join(errs...)
}
