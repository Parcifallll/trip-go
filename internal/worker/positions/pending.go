package positions

import (
	"sync"

	"github.com/google/uuid"
)

type taskState int

const (
	stateQueued taskState = iota + 1

	stateCancelled

	stateProcessing
)

type pending struct {
	mu     sync.Mutex
	states map[uuid.UUID]taskState
}

func newPending() *pending {
	return &pending{states: make(map[uuid.UUID]taskState)}
}

func (p *pending) reserve(id uuid.UUID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.states[id]; ok {
		return false
	}
	p.states[id] = stateQueued

	return true
}

func (p *pending) release(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()

	delete(p.states, id)
}

func (p *pending) cancel(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.states[id] == stateQueued {
		p.states[id] = stateCancelled
	}
}

func (p *pending) claim(id uuid.UUID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	switch p.states[id] {
	case stateQueued:
		p.states[id] = stateProcessing
		return true
	case stateCancelled:
		delete(p.states, id)
		return false
	default:
		return false
	}
}

func (p *pending) done(id uuid.UUID) {
	p.mu.Lock()
	defer p.mu.Unlock()

	delete(p.states, id)
}

func (p *pending) size() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.states)
}
