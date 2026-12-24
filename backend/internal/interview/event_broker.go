package interview

import "sync"

const defaultBrokerBuffer = 64

// EventBroker provides lightweight, session-scoped in-process Pub/Sub wakeup
// notifications on top of the durable SQLite event ledger.
//
// Slow subscribers are intentionally never allowed to block ledger writers:
// Publish is non-blocking, and any overflow is safely recovered via low-rate
// reconciliation or Last-Event-ID replay from SQLite.
type EventBroker struct {
	mu          sync.RWMutex
	subscribers map[string]map[chan SessionEventSummary]struct{}
}

func NewEventBroker() *EventBroker {
	return &EventBroker{
		subscribers: make(map[string]map[chan SessionEventSummary]struct{}),
	}
}

// Subscribe registers a buffered channel for sessionID and returns a channel
// together with an idempotent unsubscribe cleanup function.
func (b *EventBroker) Subscribe(sessionID string) (<-chan SessionEventSummary, func()) {
	ch := make(chan SessionEventSummary, defaultBrokerBuffer)
	if b == nil || sessionID == "" {
		return ch, func() {}
	}
	b.mu.Lock()
	set := b.subscribers[sessionID]
	if set == nil {
		set = make(map[chan SessionEventSummary]struct{})
		b.subscribers[sessionID] = set
	}
	set[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsubscribe := func() {
		once.Do(func() {
			b.mu.Lock()
			if current := b.subscribers[sessionID]; current != nil {
				delete(current, ch)
				if len(current) == 0 {
					delete(b.subscribers, sessionID)
				}
			}
			b.mu.Unlock()
		})
	}
	return ch, unsubscribe
}

// Publish fans out event to all active subscribers for sessionID without blocking.
func (b *EventBroker) Publish(sessionID string, event SessionEventSummary) {
	if b == nil || sessionID == "" {
		return
	}
	b.mu.RLock()
	set := b.subscribers[sessionID]
	if len(set) == 0 {
		b.mu.RUnlock()
		return
	}
	targets := make([]chan SessionEventSummary, 0, len(set))
	for ch := range set {
		targets = append(targets, ch)
	}
	b.mu.RUnlock()

	for _, ch := range targets {
		select {
		case ch <- event:
		default:
		}
	}
}
