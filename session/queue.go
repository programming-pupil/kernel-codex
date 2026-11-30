package session

import (
	"context"
	"errors"
	"sync"
)

// ErrClosed means the session is over: its loop has stopped, so nothing
// submitted will be handled, and every event it sent has been read. Codex
// says InternalAgentDied in both cases.
var ErrClosed = errors.New("session closed")

// eventQueue is the event queue. It has no limit, so push never waits:
// the engine hands an event over and goes on, however slow the client
// reading it. Codex's event channel is unbounded too
// (async_channel::unbounded). Go has no unbounded channel, so this is a
// slice behind a mutex, and a channel that only says "look again".
type eventQueue struct {
	mu     sync.Mutex
	events []Event
	closed bool
	ready  chan struct{} // holds a token when a reader should look again
}

func newEventQueue() *eventQueue {
	return &eventQueue{ready: make(chan struct{}, 1)}
}

// push puts ev at the end. It never waits. Once the queue is closed it
// drops ev and returns false.
func (q *eventQueue) push(ev Event) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	q.events = append(q.events, ev)
	q.wake()
	return true
}

// close says no more events will come. Those already in can still be read.
func (q *eventQueue) close() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.closed = true
	q.wake()
}

// pop takes the first event, waiting for one if there is none. Once the
// queue is closed and empty it returns ErrClosed; if ctx ends first, its
// error.
func (q *eventQueue) pop(ctx context.Context) (Event, error) {
	for {
		q.mu.Lock()
		if len(q.events) > 0 {
			ev := q.events[0]
			q.events[0] = Event{} // let go of what it holds
			q.events = q.events[1:]
			if len(q.events) > 0 {
				q.wake() // more to read: the next reader need not wait
			}
			q.mu.Unlock()
			return ev, nil
		}
		if q.closed {
			q.wake() // so does every other reader
			q.mu.Unlock()
			return Event{}, ErrClosed
		}
		q.mu.Unlock()
		select {
		case <-q.ready:
		case <-ctx.Done():
			return Event{}, ctx.Err()
		}
	}
}

// len says how many events are waiting to be read.
func (q *eventQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.events)
}

// wake leaves a token, unless one is there already. Call it with mu held.
func (q *eventQueue) wake() {
	select {
	case q.ready <- struct{}{}:
	default:
	}
}
