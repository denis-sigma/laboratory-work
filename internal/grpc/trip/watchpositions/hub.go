package watchpositions

import (
	"errors"
	"sync"

	"github.com/google/uuid"

	domain "github.com/denis-sigma/laboratory-work/internal/domain/trip"
)

var errSlowSubscriber = errors.New("position stream buffer is full")

type subscription struct {
	positions chan domain.Position
	done      chan struct{}
	err       error // Written before done is closed.
}

// Hub delivers live positions to independent, bounded queues.
type Hub struct {
	mu       sync.Mutex
	trips    map[uuid.UUID]map[*subscription]struct{}
	capacity int
	closed   bool
}

func NewHub(capacity int) *Hub {
	return &Hub{trips: make(map[uuid.UUID]map[*subscription]struct{}), capacity: max(1, capacity)}
}

func (h *Hub) subscribe(id uuid.UUID) *subscription {
	h.mu.Lock()
	defer h.mu.Unlock()
	sub := &subscription{positions: make(chan domain.Position, h.capacity), done: make(chan struct{})}
	if h.closed {
		close(sub.done)
		return sub
	}
	if h.trips[id] == nil {
		h.trips[id] = make(map[*subscription]struct{})
	}
	h.trips[id][sub] = struct{}{}
	return sub
}

func (h *Hub) unsubscribe(id uuid.UUID, sub *subscription) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.remove(id, sub, nil)
}

func (h *Hub) remove(id uuid.UUID, sub *subscription, err error) {
	subs := h.trips[id]
	if _, ok := subs[sub]; !ok {
		return
	}
	delete(subs, sub)
	if len(subs) == 0 {
		delete(h.trips, id)
	}
	sub.err = err
	close(sub.done)
}

func (h *Hub) PublishPosition(position domain.Position) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.trips[position.TripID] {
		select {
		case sub.positions <- position:
		default:
			h.remove(position.TripID, sub, errSlowSubscriber)
		}
	}
}

func (h *Hub) FinishTrip(id uuid.UUID) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for sub := range h.trips[id] {
		h.remove(id, sub, nil)
	}
}

func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for id, subs := range h.trips {
		for sub := range subs {
			h.remove(id, sub, nil)
		}
	}
}
