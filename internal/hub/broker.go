package hub

import "sync"

// Broker fans out event sequence wakeups to active SSE subscribers keyed by runID.
type Broker struct {
	mu   sync.RWMutex
	subs map[string]map[chan int64]struct{}
}

// NewBroker constructs an empty SSE wakeup broker.
func NewBroker() *Broker {
	return &Broker{
		subs: make(map[string]map[chan int64]struct{}),
	}
}

// Subscribe registers a listener channel for runID and returns an unsubscribe cleanup function.
func (b *Broker) Subscribe(runID string) (<-chan int64, func()) {
	ch := make(chan int64, 16)
	b.mu.Lock()
	set, ok := b.subs[runID]
	if !ok {
		set = make(map[chan int64]struct{})
		b.subs[runID] = set
	}
	set[ch] = struct{}{}
	b.mu.Unlock()

	var once sync.Once
	unsub := func() {
		once.Do(func() {
			b.mu.Lock()
			if cur, exists := b.subs[runID]; exists {
				delete(cur, ch)
				if len(cur) == 0 {
					delete(b.subs, runID)
				}
			}
			b.mu.Unlock()
		})
	}
	return ch, unsub
}

// Notify wakes all active subscribers for runID without blocking.
func (b *Broker) Notify(runID string, seq int64) {
	if runID == "" {
		return
	}
	b.mu.RLock()
	set := b.subs[runID]
	targets := make([]chan int64, 0, len(set))
	for ch := range set {
		targets = append(targets, ch)
	}
	b.mu.RUnlock()

	for _, ch := range targets {
		select {
		case ch <- seq:
		default:
			// Drop stale wakeup and enqueue latest seq so slow consumers still wake up.
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- seq:
			default:
			}
		}
	}
}

// ClientCount returns the total number of active SSE subscribers across all runs.
func (b *Broker) ClientCount() int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	total := 0
	for _, set := range b.subs {
		total += len(set)
	}
	return total
}
