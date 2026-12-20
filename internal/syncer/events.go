package syncer

import (
	"sync"
	"time"
)

// Event represents a real-time SSE event pushed to connected clients.
type Event struct {
	Type        string `json:"type"`
	AccountID   string `json:"accountId,omitempty"`
	DaemonState string `json:"daemonState,omitempty"`
	ItemPath    string `json:"itemPath,omitempty"`
	Message     string `json:"message,omitempty"`
	Timestamp   string `json:"timestamp"`
}

// EventBus fans out Events to active SSE subscribers.
type EventBus struct {
	mu   sync.RWMutex
	subs map[chan Event]struct{}
}

func NewEventBus() *EventBus {
	return &EventBus{
		subs: make(map[chan Event]struct{}),
	}
}

func (b *EventBus) Subscribe() chan Event {
	ch := make(chan Event, 64)
	b.mu.Lock()
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return ch
}

func (b *EventBus) Unsubscribe(ch chan Event) {
	b.mu.Lock()
	if _, ok := b.subs[ch]; ok {
		delete(b.subs, ch)
		close(ch)
	}
	b.mu.Unlock()
}

func (b *EventBus) Publish(ev Event) {
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().UTC().Format(time.RFC3339)
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	for ch := range b.subs {
		select {
		case ch <- ev:
		default:
			// Drop if subscriber is too slow to avoid blocking syncer
		}
	}
}
