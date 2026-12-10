package watch

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	"github.com/Parcifallll/trip-go/internal/domain/position"
)

var (
	// ErrTripFinished причина закрытия: поездка завершилась, передавать больше нечего.
	ErrTripFinished = errors.New("trip finished")
	// ErrSlowConsumer причина закрытия: подписчик не успевает читать, его буфер переполнен.
	ErrSlowConsumer = errors.New("slow consumer")
	// ErrClosed причина закрытия: сервис останавливается.
	ErrClosed = errors.New("hub closed")
)

type metrics interface {
	SlowConsumerClosed()
}

// Hub рассылает сохранённые координаты подписчикам поездки. У каждого подписчика свой
// ограниченный буфер: медленный клиент не тормозит остальных и не копит память, а при
// переполнении его подписка закрывается. Горутин Hub не создаёт.
type Hub struct {
	mu      sync.Mutex
	subs    map[uuid.UUID]map[*Subscription]struct{}
	buffer  int
	closed  bool
	metrics metrics
}

func New(buffer int, metrics metrics) (*Hub, error) {
	if buffer <= 0 {
		return nil, errors.New("watch: buffer size must be positive")
	}

	return &Hub{
		subs:    make(map[uuid.UUID]map[*Subscription]struct{}),
		buffer:  buffer,
		metrics: metrics,
	}, nil
}

// Subscription это одна открытая подписка на координаты поездки.
type Subscription struct {
	hub    *Hub
	tripID uuid.UUID
	ch     chan position.Position
	done   bool
	err    error
}

// C отдаёт координаты. Канал закрывается, когда подписка закончилась; причину даёт Err.
func (s *Subscription) C() <-chan position.Position {
	return s.ch
}

// Err возвращает причину закрытия канала: nil, если подписчик закрыл подписку сам.
func (s *Subscription) Err() error {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	return s.err
}

// Close снимает подписку. Безопасно вызывать повторно и после закрытия хабом.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()

	s.hub.finishLocked(s, nil)
}

func (h *Hub) Subscribe(tripID uuid.UUID) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return nil, ErrClosed
	}

	s := &Subscription{hub: h, tripID: tripID, ch: make(chan position.Position, h.buffer)}

	if h.subs[tripID] == nil {
		h.subs[tripID] = make(map[*Subscription]struct{})
	}

	h.subs[tripID][s] = struct{}{}

	return s, nil
}

// Publish раздаёт точку всем подписчикам её поездки и никогда не блокируется.
func (h *Hub) Publish(p position.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for s := range h.subs[p.TripID] {
		select {
		case s.ch <- p:
		default:
			h.finishLocked(s, ErrSlowConsumer)

			if h.metrics != nil {
				h.metrics.SlowConsumerClosed()
			}
		}
	}
}

// TripFinished закрывает все подписки поездки.
func (h *Hub) TripFinished(tripID uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for s := range h.subs[tripID] {
		h.finishLocked(s, ErrTripFinished)
	}
}

// Close закрывает все подписки и не принимает новые.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.closed = true

	for _, set := range h.subs {
		for s := range set {
			h.finishLocked(s, ErrClosed)
		}
	}
}

// Subscribers возвращает число открытых подписок.
func (h *Hub) Subscribers() int64 {
	h.mu.Lock()
	defer h.mu.Unlock()

	var n int64
	for _, set := range h.subs {
		n += int64(len(set))
	}

	return n
}

// finishLocked вызывается под h.mu: из-за этого Publish никогда не пишет в закрытый канал.
func (h *Hub) finishLocked(s *Subscription, reason error) {
	if s.done {
		return
	}

	s.done = true
	s.err = reason

	delete(h.subs[s.tripID], s)
	if len(h.subs[s.tripID]) == 0 {
		delete(h.subs, s.tripID)
	}

	close(s.ch)
}
