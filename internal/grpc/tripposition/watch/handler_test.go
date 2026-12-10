package watch_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"
	"go.uber.org/mock/gomock"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/domain/trip"
	tripv1 "github.com/Parcifallll/trip-go/internal/generated/trip/v1"
	grpcwatch "github.com/Parcifallll/trip-go/internal/grpc/tripposition/watch"
	"github.com/Parcifallll/trip-go/internal/watch"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

var (
	tripID  = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	errBoom = errors.New("boom")
)

// fakeStream принимает отправленные клиенту точки и сообщает о каждой в канал.
type fakeStream struct {
	grpc.ServerStream

	ctx  context.Context
	sent chan *tripv1.Position
}

func newFakeStream(ctx context.Context) *fakeStream {
	return &fakeStream{ctx: ctx, sent: make(chan *tripv1.Position, 16)}
}

func (s *fakeStream) Context() context.Context { return s.ctx }

func (s *fakeStream) Send(p *tripv1.Position) error {
	s.sent <- p
	return nil
}

type fixture struct {
	hub     *watch.Hub
	trips   *MocktripGetter
	handler *grpcwatch.Handler
}

func newFixture(t *testing.T, buffer int) *fixture {
	t.Helper()

	hub, err := watch.New(buffer, nil)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	trips := NewMocktripGetter(gomock.NewController(t))

	return &fixture{hub: hub, trips: trips, handler: grpcwatch.New(trips, hub)}
}

func (f *fixture) run(ctx context.Context, stream *fakeStream) <-chan error {
	done := make(chan error, 1)

	var started sync.WaitGroup

	started.Add(1)

	go func() {
		started.Done()

		done <- f.handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: tripID.String()}, stream)
	}()

	started.Wait()

	return done
}

func (f *fixture) waitSubscribed(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(time.Second)
	for f.hub.Subscribers() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("handler did not subscribe in time")
		}

		time.Sleep(time.Millisecond)
	}
}

func activeTrip() trip.Trip {
	return trip.Trip{ID: tripID, Status: trip.StatusActive}
}

func waitDone(t *testing.T, done <-chan error) error {
	t.Helper()

	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return in time")
	}

	return nil
}

func TestHandler_StreamsSavedPositionsAndClosesWhenTripFinishes(t *testing.T) {
	f := newFixture(t, 4)
	f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(activeTrip(), nil)

	stream := newFakeStream(context.Background())
	done := f.run(context.Background(), stream)
	f.waitSubscribed(t)

	f.hub.Publish(position.Position{ID: 1, TripID: tripID})
	f.hub.Publish(position.Position{ID: 2, TripID: tripID})

	for _, want := range []int64{1, 2} {
		select {
		case got := <-stream.sent:
			if got.GetId() != want {
				t.Errorf("got position %d, want %d", got.GetId(), want)
			}
		case <-time.After(time.Second):
			t.Fatalf("position %d was not sent", want)
		}
	}

	f.hub.TripFinished(tripID)

	if err := waitDone(t, done); err != nil {
		t.Errorf("stream must end cleanly when the trip finishes, got: %v", err)
	}
	if got := f.hub.Subscribers(); got != 0 {
		t.Errorf("subscribers = %d, want 0", got)
	}
}

func TestHandler_ClientDisconnectEndsTheStreamAndUnsubscribes(t *testing.T) {
	f := newFixture(t, 4)
	f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(activeTrip(), nil)

	ctx, cancel := context.WithCancel(context.Background())
	done := f.run(ctx, newFakeStream(ctx))
	f.waitSubscribed(t)

	cancel()

	err := waitDone(t, done)
	if status.Code(err) != codes.Canceled {
		t.Errorf("code = %s, want %s", status.Code(err), codes.Canceled)
	}
	if got := f.hub.Subscribers(); got != 0 {
		t.Errorf("subscribers = %d, want 0: the goroutine of a gone client must not linger", got)
	}
}

func TestHandler_ServiceShutdownEndsTheStreamWithUnavailable(t *testing.T) {
	f := newFixture(t, 4)
	f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(activeTrip(), nil)

	done := f.run(context.Background(), newFakeStream(context.Background()))
	f.waitSubscribed(t)

	f.hub.Close()

	if got := status.Code(waitDone(t, done)); got != codes.Unavailable {
		t.Errorf("code = %s, want %s", got, codes.Unavailable)
	}
}

func TestHandler_SubscribeAfterShutdownIsUnavailable(t *testing.T) {
	f := newFixture(t, 4)
	f.hub.Close()

	err := f.handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: tripID.String()}, newFakeStream(context.Background()))
	if got := status.Code(err); got != codes.Unavailable {
		t.Errorf("code = %s, want %s", got, codes.Unavailable)
	}
}

func TestHandler_SlowClientIsClosedWithResourceExhausted(t *testing.T) {
	f := newFixture(t, 1)
	f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(activeTrip(), nil)

	// поток, который не принимает точки: Send блокируется, пока не отменят контекст
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream := &blockingStream{ctx: ctx, release: make(chan struct{})}
	done := make(chan error, 1)

	go func() {
		done <- f.handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: tripID.String()}, stream)
	}()

	f.waitSubscribed(t)

	// первая точка уходит в Send и зависает там, вторая занимает буфер, третья его переполняет
	f.hub.Publish(position.Position{ID: 1, TripID: tripID})
	stream.waitSending(t)
	f.hub.Publish(position.Position{ID: 2, TripID: tripID})
	f.hub.Publish(position.Position{ID: 3, TripID: tripID})

	close(stream.release)

	if got := status.Code(waitDone(t, done)); got != codes.ResourceExhausted {
		t.Errorf("code = %s, want %s", got, codes.ResourceExhausted)
	}
}

type blockingStream struct {
	grpc.ServerStream

	ctx     context.Context
	release chan struct{}
	once    sync.Once
	sending chan struct{}
	initMu  sync.Mutex
}

func (s *blockingStream) Context() context.Context { return s.ctx }

func (s *blockingStream) signal() chan struct{} {
	s.initMu.Lock()
	defer s.initMu.Unlock()

	if s.sending == nil {
		s.sending = make(chan struct{})
	}

	return s.sending
}

func (s *blockingStream) Send(*tripv1.Position) error {
	s.once.Do(func() { close(s.signal()) })
	<-s.release

	return nil
}

func (s *blockingStream) waitSending(t *testing.T) {
	t.Helper()

	select {
	case <-s.signal():
	case <-time.After(time.Second):
		t.Fatal("the handler never called Send")
	}
}

func TestHandler_UnknownOrCompletedTripIsRejectedBeforeStreaming(t *testing.T) {
	tests := []struct {
		name string
		trip trip.Trip
		err  error
		want codes.Code
	}{
		{"not found", trip.Trip{}, trip.ErrTripNotFound, codes.NotFound},
		{"completed", trip.Trip{ID: tripID, Status: trip.StatusCompleted}, nil, codes.FailedPrecondition},
		{"other error", trip.Trip{}, errBoom, codes.Internal},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, 4)
			f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(tt.trip, tt.err)

			err := f.handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: tripID.String()}, newFakeStream(context.Background()))
			if got := status.Code(err); got != tt.want {
				t.Errorf("code = %s, want %s", got, tt.want)
			}
			if got := f.hub.Subscribers(); got != 0 {
				t.Errorf("subscribers = %d, want 0: the subscription must be released", got)
			}
		})
	}
}

func TestHandler_InvalidTripIDNeverSubscribes(t *testing.T) {
	f := newFixture(t, 4)

	err := f.handler.Handle(&tripv1.WatchTripPositionsRequest{TripId: "x"}, newFakeStream(context.Background()))
	if got := status.Code(err); got != codes.InvalidArgument {
		t.Errorf("code = %s, want %s", got, codes.InvalidArgument)
	}
}

func TestHandler_SeveralSubscribersAllGetThePosition(t *testing.T) {
	f := newFixture(t, 4)
	f.trips.EXPECT().Execute(gomock.Any(), tripID).Return(activeTrip(), nil).Times(2)

	s1, s2 := newFakeStream(context.Background()), newFakeStream(context.Background())
	d1, d2 := f.run(context.Background(), s1), f.run(context.Background(), s2)

	deadline := time.Now().Add(time.Second)
	for f.hub.Subscribers() < 2 {
		if time.Now().After(deadline) {
			t.Fatal("both handlers must subscribe")
		}

		time.Sleep(time.Millisecond)
	}

	f.hub.Publish(position.Position{ID: 9, TripID: tripID})

	for _, s := range []*fakeStream{s1, s2} {
		select {
		case got := <-s.sent:
			if got.GetId() != 9 {
				t.Errorf("got %d, want 9", got.GetId())
			}
		case <-time.After(time.Second):
			t.Fatal("a subscriber did not get the position")
		}
	}

	f.hub.TripFinished(tripID)

	if err := waitDone(t, d1); err != nil {
		t.Errorf("first stream: %v", err)
	}
	if err := waitDone(t, d2); err != nil {
		t.Errorf("second stream: %v", err)
	}
}
