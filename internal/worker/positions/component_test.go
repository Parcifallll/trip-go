package positions_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"

	"github.com/Parcifallll/trip-go/internal/model"
	"github.com/Parcifallll/trip-go/internal/worker/positions"
)

const waitTimeout = 5 * time.Second

var errBoom = errors.New("boom")

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func staleTrip(n byte) model.StaleTrip {
	return model.StaleTrip{
		TripID:   uuid.UUID{15: n},
		DriverID: uuid.UUID{14: 1, 15: n},
	}
}

type fakeTicker struct {
	ch chan time.Time
}

func newFakeTicker() *fakeTicker { return &fakeTicker{ch: make(chan time.Time)} }

func (f *fakeTicker) C() <-chan time.Time { return f.ch }

func (f *fakeTicker) Stop() {}

func (f *fakeTicker) tick(t *testing.T) {
	t.Helper()

	select {
	case f.ch <- time.Now():
	case <-time.After(waitTimeout):
		t.Fatal("the scanner did not accept the tick")
	}
}

type finderScript struct {
	mu    sync.Mutex
	trips []model.StaleTrip
	errs  []error
}

func (f *finderScript) set(trips ...model.StaleTrip) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.trips = trips
}

func (f *finderScript) list() ([]model.StaleTrip, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if len(f.errs) > 0 {
		err := f.errs[0]
		f.errs = f.errs[1:]

		return nil, err
	}

	return slices.Clone(f.trips), nil
}

type pushScript struct {
	started chan uuid.UUID
	gate    chan struct{}
	once    sync.Once

	mu       sync.Mutex
	calls    []uuid.UUID
	failFor  map[uuid.UUID]error
	panicFor map[uuid.UUID]bool
}

func newPushScript(blocking bool) *pushScript {
	p := &pushScript{
		started:  make(chan uuid.UUID, 100),
		failFor:  make(map[uuid.UUID]error),
		panicFor: make(map[uuid.UUID]bool),
	}
	if blocking {
		p.gate = make(chan struct{})
	}

	return p
}

func (p *pushScript) call(ctx context.Context, tripID uuid.UUID) error {
	p.mu.Lock()
	p.calls = append(p.calls, tripID)
	err := p.failFor[tripID]
	shouldPanic := p.panicFor[tripID]
	p.mu.Unlock()

	p.started <- tripID

	if shouldPanic {
		panic("push script panic")
	}

	if p.gate != nil {
		select {
		case <-p.gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}

	return err
}

func (p *pushScript) release() {
	if p.gate != nil {
		p.once.Do(func() { close(p.gate) })
	}
}

func (p *pushScript) callCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.calls)
}

func (p *pushScript) waitStarted(t *testing.T) uuid.UUID {
	t.Helper()

	select {
	case id := <-p.started:
		return id
	case <-time.After(waitTimeout):
		t.Fatal("Push Service was not called")
		return uuid.Nil
	}
}

type recorder struct {
	stale    chan string
	requests chan string
}

func newRecorder() *recorder {
	return &recorder{stale: make(chan string, 100), requests: make(chan string, 100)}
}

func (r *recorder) StaleCheck(_ context.Context, result string) { r.stale <- result }

func (r *recorder) PositionRequest(_ context.Context, result string) { r.requests <- result }

func (r *recorder) PositionRequestDuration(context.Context, string, time.Duration) {}

func (r *recorder) waitStale(t *testing.T, n int) []string {
	t.Helper()

	return collect(t, r.stale, n)
}

func (r *recorder) waitRequests(t *testing.T, n int) []string {
	t.Helper()

	return collect(t, r.requests, n)
}

func collect(t *testing.T, ch <-chan string, n int) []string {
	t.Helper()

	got := make([]string, 0, n)
	for range n {
		select {
		case v := <-ch:
			got = append(got, v)
		case <-time.After(waitTimeout):
			t.Fatalf("got %d events %v, want %d", len(got), got, n)
		}
	}

	return got
}

func assertEvents(t *testing.T, got []string, want ...string) {
	t.Helper()

	if !slices.Equal(got, want) {
		t.Fatalf("events = %v, want %v", got, want)
	}
}

type fixture struct {
	c      *positions.Component
	finder *finderScript
	pusher *pushScript
	rec    *recorder
	ticker *fakeTicker
}

func defaultConfig() positions.Config {
	return positions.Config{
		CheckInterval: 30 * time.Second,
		StaleAfter:    time.Minute,
		Workers:       1,
		QueueSize:     10,
		PushTimeout:   time.Second,
	}
}

func newFixture(t *testing.T, cfg positions.Config, blocking bool) *fixture {
	t.Helper()

	f := newFixtureWithoutStart(t, cfg, blocking)
	f.c.Start(context.Background())

	t.Cleanup(func() {
		f.pusher.release()
		_ = f.shutdown()
	})

	return f
}

func (f *fixture) shutdown() error {
	ctx, cancel := context.WithTimeout(context.Background(), waitTimeout)
	defer cancel()

	return f.c.Shutdown(ctx)
}

func TestComponent_DuplicateIsNotQueuedAgain(t *testing.T) {
	f := newFixture(t, defaultConfig(), true)
	t0, t1 := staleTrip(0), staleTrip(1)
	f.finder.set(t0, t1)

	f.ticker.tick(t)
	assertEvents(t, f.rec.waitStale(t, 2), positions.ResultQueued, positions.ResultQueued)

	f.pusher.waitStarted(t)

	f.ticker.tick(t)
	assertEvents(t, f.rec.waitStale(t, 2), positions.ResultDuplicate, positions.ResultDuplicate)
}

func TestComponent_CancelBetweenQueueAndProcessing(t *testing.T) {
	f := newFixture(t, defaultConfig(), true)
	t0, t1 := staleTrip(0), staleTrip(1)
	f.finder.set(t0, t1)

	f.ticker.tick(t)
	f.rec.waitStale(t, 2)

	if got := f.pusher.waitStarted(t); got != t0.TripID {
		t.Fatalf("first request is for %s, want %s", got, t0.TripID)
	}

	f.c.Cancel(t1.TripID)
	f.pusher.release()

	if err := f.shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	assertEvents(t, f.rec.waitRequests(t, 2), positions.OutcomeSuccess, positions.OutcomeCancelled)
	if got := f.pusher.callCount(); got != 1 {
		t.Fatalf("Push Service was called %d times, want 1", got)
	}
}

func TestComponent_QueueOverflowDropsInsteadOfBlocking(t *testing.T) {
	cfg := defaultConfig()
	cfg.QueueSize = 1
	f := newFixture(t, cfg, true)

	f.finder.set(staleTrip(0))
	f.ticker.tick(t)
	assertEvents(t, f.rec.waitStale(t, 1), positions.ResultQueued)
	f.pusher.waitStarted(t)

	f.finder.set(staleTrip(1), staleTrip(2), staleTrip(3))
	f.ticker.tick(t)

	assertEvents(t, f.rec.waitStale(t, 3),
		positions.ResultQueued, positions.ResultDropped, positions.ResultDropped)

	if got := f.c.QueueSize(); got != 1 {
		t.Fatalf("queue size = %d, want 1", got)
	}
}

func TestComponent_PoolRunsConfiguredNumberOfWorkers(t *testing.T) {
	cfg := defaultConfig()
	cfg.Workers = 3
	f := newFixture(t, cfg, true)
	f.finder.set(staleTrip(0), staleTrip(1), staleTrip(2), staleTrip(3), staleTrip(4), staleTrip(5))

	f.ticker.tick(t)
	f.rec.waitStale(t, 6)

	for range cfg.Workers {
		f.pusher.waitStarted(t)
	}

	if got := f.c.ActiveWorkers(); got != 3 {
		t.Errorf("active workers = %d, want 3", got)
	}
	if got := f.c.QueueSize(); got != 3 {
		t.Errorf("queue size = %d, want 3", got)
	}

	f.pusher.release()
	if err := f.shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
	if got := f.pusher.callCount(); got != 6 {
		t.Errorf("Push Service was called %d times, want 6", got)
	}
}

func TestComponent_ParentContextCancelDoesNotStopScanner(t *testing.T) {
	f := newFixtureWithoutStart(t, defaultConfig(), false)
	f.finder.set(staleTrip(0))

	ctx, cancel := context.WithCancel(context.Background())
	f.c.Start(ctx)
	cancel()

	f.ticker.tick(t)
	assertEvents(t, f.rec.waitStale(t, 1), positions.ResultQueued)
	assertEvents(t, f.rec.waitRequests(t, 1), positions.OutcomeSuccess)

	if err := f.shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}
}

func TestComponent_ShutdownDrainsQueuedTasks(t *testing.T) {
	f := newFixture(t, defaultConfig(), true)
	f.finder.set(staleTrip(0), staleTrip(1), staleTrip(2))

	f.ticker.tick(t)
	f.rec.waitStale(t, 3)
	f.pusher.waitStarted(t)

	errCh := make(chan error, 1)
	go func() { errCh <- f.shutdown() }()

	f.pusher.release()

	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(waitTimeout):
		t.Fatal("shutdown did not finish")
	}

	if got := f.pusher.callCount(); got != 3 {
		t.Fatalf("Push Service was called %d times, want 3: queued tasks must not be lost", got)
	}
}

func TestComponent_ShutdownAbortsWorkersWhenTimeIsUp(t *testing.T) {
	f := newFixture(t, defaultConfig(), true)
	f.finder.set(staleTrip(0), staleTrip(1))

	f.ticker.tick(t)
	f.rec.waitStale(t, 2)
	f.pusher.waitStarted(t)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := f.c.Shutdown(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want %v", err, context.Canceled)
	}
	assertEvents(t, f.rec.waitRequests(t, 1), positions.OutcomeError)
	if got := f.pusher.callCount(); got != 1 {
		t.Fatalf("Push Service was called %d times, want 1: the queue must not be processed after the deadline", got)
	}
}

func TestComponent_PanicInTaskDoesNotStopTheWorker(t *testing.T) {
	f := newFixture(t, defaultConfig(), false)
	t0, t1 := staleTrip(0), staleTrip(1)
	f.pusher.panicFor[t0.TripID] = true
	f.finder.set(t0, t1)

	f.ticker.tick(t)
	f.rec.waitStale(t, 2)

	assertEvents(t, f.rec.waitRequests(t, 2), positions.OutcomeError, positions.OutcomeSuccess)
	if got := f.pusher.callCount(); got != 2 {
		t.Fatalf("Push Service was called %d times, want 2", got)
	}
}

func TestComponent_PushFailureDoesNotStopTheWorker(t *testing.T) {
	f := newFixture(t, defaultConfig(), false)
	t0, t1 := staleTrip(0), staleTrip(1)
	f.pusher.failFor[t0.TripID] = errBoom
	f.finder.set(t0, t1)

	f.ticker.tick(t)
	f.rec.waitStale(t, 2)

	assertEvents(t, f.rec.waitRequests(t, 2), positions.OutcomeError, positions.OutcomeSuccess)
	if got := f.pusher.callCount(); got != 2 {
		t.Fatalf("Push Service was called %d times, want 2", got)
	}
}

func TestComponent_ScanErrorDoesNotStopTheScanner(t *testing.T) {
	f := newFixture(t, defaultConfig(), false)
	f.finder.errs = []error{errBoom}
	f.finder.set(staleTrip(0))

	f.ticker.tick(t)
	f.ticker.tick(t)

	assertEvents(t, f.rec.waitStale(t, 1), positions.ResultQueued)
}

func TestNew_RejectsInvalidConfig(t *testing.T) {
	cfg := defaultConfig()
	cfg.Workers = 0

	ctrl := gomock.NewController(t)

	_, err := positions.New(cfg, NewMockstaleTripFinder(ctrl), NewMockpusher(ctrl), newRecorder(),
		noop.NewTracerProvider().Tracer("test"),
		slog.New(slog.NewTextHandler(io.Discard, nil)))

	if err == nil {
		t.Fatal("expected an error for zero workers")
	}
}

func newFixtureWithoutStart(t *testing.T, cfg positions.Config, blocking bool) *fixture {
	t.Helper()

	return newFixtureWithTracer(t, cfg, blocking, noop.NewTracerProvider().Tracer("test"))
}

func newFixtureWithTracer(t *testing.T, cfg positions.Config, blocking bool, tracer trace.Tracer) *fixture {
	t.Helper()

	f := &fixture{
		finder: &finderScript{},
		pusher: newPushScript(blocking),
		rec:    newRecorder(),
		ticker: newFakeTicker(),
	}

	ctrl := gomock.NewController(t)

	finderMock := NewMockstaleTripFinder(ctrl)
	finderMock.EXPECT().ListStale(gomock.Any(), gomock.Any()).
		DoAndReturn(func(context.Context, time.Duration) ([]model.StaleTrip, error) { return f.finder.list() }).
		AnyTimes()

	pusherMock := NewMockpusher(ctrl)
	pusherMock.EXPECT().RequestPosition(gomock.Any(), gomock.Any(), gomock.Any()).
		DoAndReturn(func(ctx context.Context, tripID, _ uuid.UUID) error { return f.pusher.call(ctx, tripID) }).
		AnyTimes()

	c, err := positions.New(
		cfg, finderMock, pusherMock, f.rec, tracer,
		slog.New(slog.NewTextHandler(io.Discard, nil)),
		positions.WithTickerFactory(func(time.Duration) positions.Ticker { return f.ticker }),
	)
	if err != nil {
		t.Fatalf("new component: %v", err)
	}
	f.c = c

	return f
}

func TestComponent_RequestSpanIsLinkedToScanSpan(t *testing.T) {
	recorder := tracetest.NewSpanRecorder()
	provider := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(recorder))
	t.Cleanup(func() { _ = provider.Shutdown(context.Background()) })

	f := newFixtureWithTracer(t, defaultConfig(), false, provider.Tracer("test"))
	f.c.Start(context.Background())
	t.Cleanup(func() { _ = f.shutdown() })
	f.finder.set(staleTrip(0))

	f.ticker.tick(t)
	f.rec.waitStale(t, 1)
	f.rec.waitRequests(t, 1)

	if err := f.shutdown(); err != nil {
		t.Fatalf("shutdown: %v", err)
	}

	var scan, request tracetest.SpanStub
	for _, span := range tracetest.SpanStubsFromReadOnlySpans(recorder.Ended()) {
		switch span.Name {
		case "positions.scan":
			scan = span
		case "positions.request":
			request = span
		}
	}

	if !scan.SpanContext.IsValid() || !request.SpanContext.IsValid() {
		t.Fatalf("scan and request spans must both be recorded, got scan=%v request=%v", scan.SpanContext, request.SpanContext)
	}
	if request.Parent.IsValid() {
		t.Errorf("request span must be a root span, parent = %v", request.Parent)
	}
	if request.SpanContext.TraceID() == scan.SpanContext.TraceID() {
		t.Error("request span must start its own trace")
	}
	if len(request.Links) != 1 || request.Links[0].SpanContext.SpanID() != scan.SpanContext.SpanID() {
		t.Errorf("links = %v, want one link to the scan span %v", request.Links, scan.SpanContext)
	}
}
