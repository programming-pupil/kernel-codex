package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

// TestQueueNeverWaits: push puts away 100,000 events with nobody reading;
// a channel with a limit would have stopped at the limit and waited.
func TestQueueNeverWaits(t *testing.T) {
	q := newEventQueue()
	done := make(chan struct{})
	go func() {
		for i := range 100_000 {
			q.push(Event{ID: string(rune('a' + i%26))})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("push waited for a reader")
	}
	if n := q.len(); n != 100_000 {
		t.Errorf("queue holds %d events, want 100000", n)
	}
}

// TestQueueOrder: events come out in the order they went in.
func TestQueueOrder(t *testing.T) {
	q := newEventQueue()
	for _, id := range []string{"1", "2", "3"} {
		q.push(Event{ID: id})
	}
	for _, want := range []string{"1", "2", "3"} {
		ev, err := q.pop(context.Background())
		if err != nil || ev.ID != want {
			t.Fatalf("pop = %q, %v; want %q", ev.ID, err, want)
		}
	}
}

// TestQueuePopWaits: pop waits for an event, or for ctx to end.
func TestQueuePopWaits(t *testing.T) {
	q := newEventQueue()
	go func() {
		time.Sleep(20 * time.Millisecond)
		q.push(Event{ID: "late"})
	}()
	ev, err := q.pop(context.Background())
	if err != nil || ev.ID != "late" {
		t.Fatalf("pop = %q, %v; want the late event", ev.ID, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := q.pop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("pop on an empty queue = %v, want the deadline", err)
	}
}

// TestQueueClose: after close, what is left can still be read, then
// ErrClosed, for every reader; a push is dropped.
func TestQueueClose(t *testing.T) {
	q := newEventQueue()
	q.push(Event{ID: "last"})
	q.close()
	if q.push(Event{ID: "too late"}) {
		t.Error("push after close was taken")
	}
	if ev, err := q.pop(context.Background()); err != nil || ev.ID != "last" {
		t.Fatalf("pop = %q, %v; want the event pushed before close", ev.ID, err)
	}
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			if _, err := q.pop(context.Background()); !errors.Is(err, ErrClosed) {
				t.Errorf("pop on a closed, empty queue = %v, want ErrClosed", err)
			}
		})
	}
	wg.Wait()
}

// TestQueueManyWriters: events pushed from many goroutines at once all
// get through, once each. Run with -race.
func TestQueueManyWriters(t *testing.T) {
	q := newEventQueue()
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Go(func() {
			for range 1000 {
				q.push(Event{ID: string(rune('A' + w))})
			}
		})
	}
	got := map[string]int{}
	for range 8000 {
		ev, err := q.pop(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got[ev.ID]++
	}
	wg.Wait()
	for w := range 8 {
		if n := got[string(rune('A'+w))]; n != 1000 {
			t.Errorf("writer %d: %d events read, want 1000", w, n)
		}
	}
}
