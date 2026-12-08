package positions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/Parcifallll/trip-go/internal/model"
)

type Config struct {
	CheckInterval time.Duration
	StaleAfter    time.Duration
	Workers       int
	QueueSize     int
	PushTimeout   time.Duration
}

func (c Config) validate() error {
	switch {
	case c.CheckInterval <= 0:
		return errors.New("check interval must be positive")
	case c.StaleAfter <= 0:
		return errors.New("stale after must be positive")
	case c.Workers <= 0:
		return errors.New("workers must be positive")
	case c.QueueSize <= 0:
		return errors.New("queue size must be positive")
	case c.PushTimeout <= 0:
		return errors.New("push timeout must be positive")
	}

	return nil
}

type Option func(*Component)

func WithTickerFactory(f TickerFactory) Option {
	return func(c *Component) { c.newTicker = f }
}

type task struct {
	trip model.StaleTrip
	scan trace.SpanContext
}

type Component struct {
	cfg     Config
	finder  staleTripFinder
	push    pusher
	metrics metrics
	tracer  trace.Tracer
	logger  *slog.Logger

	newTicker TickerFactory

	queue   chan task
	pending *pending
	active  atomic.Int32

	stopScan  context.CancelFunc
	abortWork context.CancelFunc
	scanDone  chan struct{}
	workers   sync.WaitGroup
}

func New(
	cfg Config,
	finder staleTripFinder,
	push pusher,
	m metrics,
	tracer trace.Tracer,
	logger *slog.Logger,
	opts ...Option,
) (*Component, error) {
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid positions config: %w", err)
	}

	c := &Component{
		cfg:       cfg,
		finder:    finder,
		push:      push,
		metrics:   m,
		tracer:    tracer,
		logger:    logger,
		newTicker: newTimeTicker,
		queue:     make(chan task, cfg.QueueSize),
		pending:   newPending(),
		scanDone:  make(chan struct{}),
	}
	for _, opt := range opts {
		opt(c)
	}

	return c, nil
}

func (c *Component) Start(ctx context.Context) {
	scanCtx, stopScan := context.WithCancel(context.WithoutCancel(ctx))
	c.stopScan = stopScan

	workCtx, abortWork := context.WithCancel(context.WithoutCancel(ctx))
	c.abortWork = abortWork

	go c.scanLoop(scanCtx)

	for range c.cfg.Workers {
		c.workers.Add(1)
		go c.workerLoop(workCtx)
	}

	c.logger.InfoContext(ctx, "positions component started",
		"workers", c.cfg.Workers,
		"queue_size", c.cfg.QueueSize,
		"check_interval", c.cfg.CheckInterval.String(),
		"stale_after", c.cfg.StaleAfter.String(),
	)
}

func (c *Component) Shutdown(ctx context.Context) error {
	c.stopScan()
	<-c.scanDone

	drained := make(chan struct{})
	go func() {
		c.workers.Wait()
		close(drained)
	}()

	select {
	case <-drained:
		c.abortWork()
		c.logger.InfoContext(ctx, "positions component stopped")

		return nil
	case <-ctx.Done():
		c.abortWork()
		<-drained
		c.logger.WarnContext(ctx, "positions component stopped before the queue was drained",
			"abandoned_tasks", len(c.queue),
		)

		return fmt.Errorf("drain positions queue: %w", ctx.Err())
	}
}

func (c *Component) Cancel(tripID uuid.UUID) {
	c.pending.cancel(tripID)
}

func (c *Component) QueueSize() int {
	return len(c.queue)
}

func (c *Component) ActiveWorkers() int {
	return int(c.active.Load())
}

func (c *Component) scanLoop(ctx context.Context) {
	defer close(c.scanDone)
	defer close(c.queue)

	ticker := c.newTicker(c.cfg.CheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C():
			c.scan(ctx)
		}
	}
}

func (c *Component) scan(ctx context.Context) {
	ctx, span := c.tracer.Start(ctx, "positions.scan")
	defer span.End()

	trips, err := c.finder.ListStale(ctx, c.cfg.StaleAfter)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		span.RecordError(err)
		span.SetStatus(codes.Error, "list stale trips failed")
		c.logger.ErrorContext(ctx, "list stale trips failed", "error", err)

		return
	}

	span.SetAttributes(attribute.Int("positions.stale_trips", len(trips)))

	link := span.SpanContext()
	for _, s := range trips {
		if ctx.Err() != nil {
			return
		}
		c.enqueue(ctx, task{trip: s, scan: link})
	}
}

func (c *Component) enqueue(ctx context.Context, t task) {
	if !c.pending.reserve(t.trip.TripID) {
		c.metrics.StaleCheck(ctx, ResultDuplicate)

		return
	}

	select {
	case c.queue <- t:
		c.metrics.StaleCheck(ctx, ResultQueued)
	default:
		c.pending.release(t.trip.TripID)
		c.metrics.StaleCheck(ctx, ResultDropped)
		c.logger.WarnContext(ctx, "position request dropped: queue is full",
			"trip_id", t.trip.TripID,
			"queue_size", c.cfg.QueueSize,
		)
	}
}

func (c *Component) workerLoop(ctx context.Context) {
	defer c.workers.Done()

	for t := range c.queue {
		if ctx.Err() != nil {
			c.pending.release(t.trip.TripID)

			return
		}

		c.safeHandle(ctx, t)
	}
}

func (c *Component) safeHandle(ctx context.Context, t task) {
	defer func() {
		r := recover()
		if r == nil {
			return
		}

		c.pending.done(t.trip.TripID)
		c.metrics.PositionRequest(ctx, OutcomeError)
		c.logger.ErrorContext(ctx, "position request panicked",
			"trip_id", t.trip.TripID,
			"panic", fmt.Sprint(r),
			"stack", string(debug.Stack()),
		)
	}()

	c.handle(ctx, t)
}

func (c *Component) handle(ctx context.Context, t task) {
	ctx, span := c.tracer.Start(ctx, "positions.request",
		trace.WithNewRoot(),
		trace.WithLinks(trace.Link{SpanContext: t.scan}),
		trace.WithAttributes(attribute.String("trip.id", t.trip.TripID.String())),
	)
	defer span.End()

	if !c.pending.claim(t.trip.TripID) {
		span.SetAttributes(attribute.String("positions.result", OutcomeCancelled))
		c.metrics.PositionRequest(ctx, OutcomeCancelled)

		return
	}
	defer c.pending.done(t.trip.TripID)

	c.active.Add(1)
	defer c.active.Add(-1)

	reqCtx, cancel := context.WithTimeout(ctx, c.cfg.PushTimeout)
	defer cancel()

	start := time.Now()
	err := c.push.RequestPosition(reqCtx, t.trip.TripID, t.trip.DriverID)
	elapsed := time.Since(start)

	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "position request failed")
		span.SetAttributes(attribute.String("positions.result", OutcomeError))
		c.metrics.PositionRequest(ctx, OutcomeError)
		c.metrics.PositionRequestDuration(ctx, OutcomeError, elapsed)
		c.logger.WarnContext(ctx, "position request failed",
			"trip_id", t.trip.TripID,
			"driver_id", t.trip.DriverID,
			"error", err,
		)

		return
	}

	span.SetAttributes(attribute.String("positions.result", OutcomeSuccess))
	c.metrics.PositionRequest(ctx, OutcomeSuccess)
	c.metrics.PositionRequestDuration(ctx, OutcomeSuccess, elapsed)
}
