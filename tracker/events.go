package tracker

import (
	"encoding/json"
	"sync"
)

type Event struct {
	Type    string          `json:"type"`
	Name    string          `json:"name"`
	Payload json.RawMessage `json:"payload"`
}

// EventHandler receives immutable snapshots in publication order and can call the client.
type EventHandler func(Event)

type eventBus struct {
	mu       sync.Mutex
	wake     *sync.Cond
	queue    []Event
	stopping bool
	drained  chan struct{}
	handler  EventHandler
}

func newEventBus(handler EventHandler) *eventBus {
	b := &eventBus{handler: handler, drained: make(chan struct{})}
	b.wake = sync.NewCond(&b.mu)
	go b.dispatch()
	return b
}

func (b *eventBus) publish(name string, value any) {
	if b.handler == nil {
		return
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	b.enqueue(Event{"event", name, data})
}

func (b *eventBus) enqueue(event Event) {
	if b.handler == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.stopping {
		b.queue = append(b.queue, event)
		b.wake.Signal()
	}
}

func (b *eventBus) stop() {
	b.mu.Lock()
	b.stopping = true
	b.wake.Signal()
	b.mu.Unlock()
}

func (b *eventBus) dispatch() {
	defer close(b.drained)
	for {
		b.mu.Lock()
		for len(b.queue) == 0 && !b.stopping {
			b.wake.Wait()
		}
		batch := b.queue
		b.queue = nil
		stop := b.stopping
		b.mu.Unlock()
		for _, event := range batch {
			b.handler(event)
		}
		if stop {
			return
		}
	}
}
