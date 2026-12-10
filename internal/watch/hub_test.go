package watch_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/goleak"

	"github.com/Parcifallll/trip-go/internal/domain/position"
	"github.com/Parcifallll/trip-go/internal/watch"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

var (
	tripA = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	tripB = uuid.MustParse("22222222-2222-2222-2222-222222222222")
)

type slowCounter struct {
	mu sync.Mutex
	n  int
}

func (c *slowCounter) SlowConsumerClosed() {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
}

func (c *slowCounter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.n
}

func newHub(t *testing.T, buffer int) (*watch.Hub, *slowCounter) {
	t.Helper()

	m := &slowCounter{}

	h, err := watch.New(buffer, m)
	if err != nil {
		t.Fatalf("new hub: %v", err)
	}

	return h, m
}

func pos(tripID uuid.UUID, id int64) position.Position {
	return position.Position{ID: id, TripID: tripID}
}

func receive(t *testing.T, s *watch.Subscription) position.Position {
	t.Helper()

	select {
	case p, ok := <-s.C():
		if !ok {
			t.Fatal("channel closed, want a position")
		}

		return p
	case <-time.After(time.Second):
		t.Fatal("no position received in time")
	}

	return position.Position{}
}

func assertClosed(t *testing.T, s *watch.Subscription, wantErr error) {
	t.Helper()

	select {
	case _, ok := <-s.C():
		if ok {
			t.Fatal("got a position, want a closed channel")
		}
	case <-time.After(time.Second):
		t.Fatal("channel was not closed in time")
	}

	if err := s.Err(); !errors.Is(err, wantErr) || (wantErr == nil && err != nil) {
		t.Errorf("err = %v, want %v", err, wantErr)
	}
}

func TestNew_RejectsNonPositiveBuffer(t *testing.T) {
	if _, err := watch.New(0, nil); err == nil {
		t.Fatal("expected an error")
	}
}

func TestHub_PublishReachesEverySubscriberOfTheTripOnly(t *testing.T) {
	h, _ := newHub(t, 4)

	a1, _ := h.Subscribe(tripA)
	a2, _ := h.Subscribe(tripA)
	b, _ := h.Subscribe(tripB)

	t.Cleanup(a1.Close)
	t.Cleanup(a2.Close)
	t.Cleanup(b.Close)

	h.Publish(pos(tripA, 1))
	h.Publish(pos(tripA, 2))

	for _, s := range []*watch.Subscription{a1, a2} {
		if got := receive(t, s); got.ID != 1 {
			t.Errorf("first position id = %d, want 1", got.ID)
		}
		if got := receive(t, s); got.ID != 2 {
			t.Errorf("second position id = %d, want 2", got.ID)
		}
	}

	select {
	case p := <-b.C():
		t.Errorf("subscriber of another trip got %+v", p)
	default:
	}
}

func TestHub_PublishWithoutSubscribersIsHarmless(t *testing.T) {
	h, _ := newHub(t, 1)

	h.Publish(pos(tripA, 1))

	if got := h.Subscribers(); got != 0 {
		t.Errorf("subscribers = %d, want 0", got)
	}
}

func TestHub_TripFinishedClosesOnlyThatTrip(t *testing.T) {
	h, _ := newHub(t, 2)

	a, _ := h.Subscribe(tripA)
	b, _ := h.Subscribe(tripB)

	t.Cleanup(b.Close)

	h.TripFinished(tripA)

	assertClosed(t, a, watch.ErrTripFinished)

	h.Publish(pos(tripB, 7))

	if got := receive(t, b); got.ID != 7 {
		t.Errorf("other trip must stay open, got %+v", got)
	}
}

func TestHub_SlowSubscriberIsClosedAndOthersAreNotAffected(t *testing.T) {
	h, metrics := newHub(t, 2)

	slow, _ := h.Subscribe(tripA)
	fast, _ := h.Subscribe(tripA)

	t.Cleanup(fast.Close)

	for i := int64(1); i <= 3; i++ {
		h.Publish(pos(tripA, i))

		// быстрый подписчик успевает читать, медленный нет
		if got := receive(t, fast); got.ID != i {
			t.Fatalf("fast subscriber got id %d, want %d", got.ID, i)
		}
	}

	if got := h.Subscribers(); got != 1 {
		t.Errorf("subscribers = %d, want 1 (the slow one is closed)", got)
	}
	if metrics.count() != 1 {
		t.Errorf("slow consumers counted = %d, want 1", metrics.count())
	}

	// всё, что успело попасть в буфер медленного подписчика, он ещё может дочитать
	if got := receive(t, slow); got.ID != 1 {
		t.Errorf("slow got id %d, want 1", got.ID)
	}
	if got := receive(t, slow); got.ID != 2 {
		t.Errorf("slow got id %d, want 2", got.ID)
	}

	assertClosed(t, slow, watch.ErrSlowConsumer)
}

func TestHub_SubscriptionCloseUnsubscribes(t *testing.T) {
	h, _ := newHub(t, 1)

	s, _ := h.Subscribe(tripA)

	s.Close()
	s.Close() // повторный вызов безопасен

	if got := h.Subscribers(); got != 0 {
		t.Errorf("subscribers = %d, want 0", got)
	}

	assertClosed(t, s, nil)

	h.Publish(pos(tripA, 1)) // в закрытую подписку писать нельзя, паники быть не должно
}

func TestHub_CloseClosesEverythingAndRejectsNewSubscribers(t *testing.T) {
	h, _ := newHub(t, 1)

	a, _ := h.Subscribe(tripA)
	b, _ := h.Subscribe(tripB)

	h.Close()

	assertClosed(t, a, watch.ErrClosed)
	assertClosed(t, b, watch.ErrClosed)

	if _, err := h.Subscribe(tripA); !errors.Is(err, watch.ErrClosed) {
		t.Errorf("subscribe after close: error = %v, want %v", err, watch.ErrClosed)
	}

	a.Close() // после закрытия хабом тоже безопасно
}

func TestHub_ConcurrentUseIsRaceFree(t *testing.T) {
	h, _ := newHub(t, 8)

	var wg sync.WaitGroup

	for range 8 {
		wg.Add(1)

		go func() {
			defer wg.Done()

			s, err := h.Subscribe(tripA)
			if err != nil {
				return
			}
			defer s.Close()

			for range 20 {
				select {
				case <-s.C():
				case <-time.After(10 * time.Millisecond):
				}
			}
		}()
	}

	wg.Add(1)

	go func() {
		defer wg.Done()

		for i := range 200 {
			h.Publish(pos(tripA, int64(i)))
		}

		h.TripFinished(tripA)
	}()

	wg.Wait()
	h.Close()

	if got := h.Subscribers(); got != 0 {
		t.Errorf("subscribers = %d, want 0", got)
	}
}
