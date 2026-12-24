package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type said struct {
	answer string
	err    error
}

// openWait has a goroutine wait under id, and returns once the request was
// sent, with where the outcome comes.
func openWait(ctx context.Context, w *waitlist[string], id string, accept func(string) (string, error)) <-chan said {
	sent, out := make(chan struct{}), make(chan said, 1)
	go func() {
		a, err := w.wait(ctx, id, accept, func() { close(sent) })
		out <- said{a, err}
	}()
	<-sent
	return out
}

// TestWaitlistByID: two requests are open; the second is answered first.
// Each wait gets its own answer.
func TestWaitlistByID(t *testing.T) {
	var w waitlist[string]
	one, two := openWait(t.Context(), &w, "one", nil), openWait(t.Context(), &w, "two", nil)
	for _, id := range []string{"two", "one"} {
		if err := w.answer(id, "to "+id); err != nil {
			t.Fatal(err)
		}
	}
	if a, b := <-one, <-two; a != (said{"to one", nil}) || b != (said{"to two", nil}) {
		t.Errorf("one got %+v, two %+v", a, b)
	}
}

// TestWaitlistAnsweredAtOnce: the client answers the moment it hears of
// the request, before wait gets to wait. The answer is not lost.
func TestWaitlistAnsweredAtOnce(t *testing.T) {
	var w waitlist[string]
	var answered error
	a, err := w.wait(t.Context(), "one", nil, func() { answered = w.answer("one", "yes") })
	if answered != nil || err != nil || a != "yes" {
		t.Errorf("answer: %v; wait = %q, %v; want the answer", answered, a, err)
	}
}

// TestWaitlistNotWaiting: an answer to a request never made, and a second
// answer to one that was: the client is told.
func TestWaitlistNotWaiting(t *testing.T) {
	var w waitlist[string]
	if err := w.answer("one", "yes"); !errors.Is(err, ErrNotWaiting) || !strings.Contains(err.Error(), "one") {
		t.Errorf("nothing was asked: %v, want ErrNotWaiting naming one", err)
	}
	out := openWait(t.Context(), &w, "one", nil)
	if err := w.answer("one", "yes"); err != nil {
		t.Fatal(err)
	}
	if err := w.answer("one", "no"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("answered twice: %v, want ErrNotWaiting", err)
	}
	if o := <-out; o != (said{"yes", nil}) {
		t.Errorf("wait = %+v, want the first answer", o)
	}
}

// TestWaitlistRefused: accept refuses an answer; the request stays open for
// a better one.
func TestWaitlistRefused(t *testing.T) {
	var w waitlist[string]
	bad := errors.New("not one of the options")
	out := openWait(t.Context(), &w, "one", func(a string) (string, error) {
		if a != "yes" {
			return "", bad
		}
		return "YES", nil
	})
	if err := w.answer("one", "maybe"); !errors.Is(err, bad) {
		t.Errorf("answer = %v, want what accept said", err)
	}
	if err := w.answer("one", "yes"); err != nil {
		t.Errorf("the second try: %v", err)
	}
	if o := <-out; o != (said{"YES", nil}) {
		t.Errorf("wait = %+v, want what accept made of it", o)
	}
}

// TestWaitlistSameID: a second request under an id that is open is
// refused, and nobody is told of it; the first goes on waiting.
func TestWaitlistSameID(t *testing.T) {
	var w waitlist[string]
	out := openWait(t.Context(), &w, "one", nil)
	sent := false
	if _, err := w.wait(t.Context(), "one", nil, func() { sent = true }); !errors.Is(err, errAsked) || sent {
		t.Errorf("wait = %v, sent %v; want errAsked, and nothing sent", err, sent)
	}
	if err := w.answer("one", "yes"); err != nil {
		t.Fatal(err)
	}
	if o := <-out; o != (said{"yes", nil}) {
		t.Errorf("the first wait = %+v, want the answer", o)
	}
}

// TestWaitlistGivenUp: what ends a wait without an answer, and what the
// wait says of it. After each, the list is empty: a late answer is told so,
// and the id is free again.
func TestWaitlistGivenUp(t *testing.T) {
	stopped, late := errors.New("the turn was stopped"), errors.New("no answer in time")
	for _, c := range []struct {
		name string
		end  func(w *waitlist[string], cancel context.CancelCauseFunc)
		want error
	}{
		{"stopped", func(_ *waitlist[string], cancel context.CancelCauseFunc) { cancel(stopped) }, stopped},
		{"no cause", func(_ *waitlist[string], cancel context.CancelCauseFunc) { cancel(nil) }, context.Canceled},
		{"dismissed", func(w *waitlist[string], _ context.CancelCauseFunc) { w.dismiss(late) }, late},
	} {
		t.Run(c.name, func(t *testing.T) {
			var w waitlist[string]
			ctx, cancel := context.WithCancelCause(t.Context())
			defer cancel(nil)
			one, two := openWait(ctx, &w, "one", nil), openWait(ctx, &w, "two", nil)
			c.end(&w, cancel)
			for _, out := range []<-chan said{one, two} {
				if o := <-out; o.answer != "" || !errors.Is(o.err, c.want) {
					t.Errorf("wait = %+v, want %v", o, c.want)
				}
			}
			if err := w.answer("one", "yes"); !errors.Is(err, ErrNotWaiting) {
				t.Errorf("a late answer: %v, want ErrNotWaiting", err)
			}
			again := openWait(t.Context(), &w, "one", nil)
			if err := w.answer("one", "yes"); err != nil {
				t.Errorf("asked again under the id: %v", err)
			}
			<-again
		})
	}
}

// TestWaitlistStopped: a turn that is stopped already asks nothing.
func TestWaitlistStopped(t *testing.T) {
	var w waitlist[string]
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	sent := false
	if _, err := w.wait(ctx, "one", nil, func() { sent = true }); !errors.Is(err, context.Canceled) || sent {
		t.Errorf("wait = %v, sent %v; want canceled, and nothing sent", err, sent)
	}
}

// TestWaitlistTimeout: the time runs out; the wait's error is the cause the
// caller gave its deadline.
func TestWaitlistTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var w waitlist[string]
		late := errors.New("no answer in time")
		ctx, cancel := context.WithTimeoutCause(t.Context(), 2*time.Minute, late)
		defer cancel()
		began := time.Now()
		_, err := w.wait(ctx, "one", nil, func() {})
		if !errors.Is(err, late) || time.Since(began) != 2*time.Minute {
			t.Errorf("wait = %v after %v; want the cause, after 2m", err, time.Since(began))
		}
	})
}

// TestWaitlistRace: an answer and a stop come at the same moment, over and
// over. Whichever wins, the two sides agree: the client hears its answer
// was taken exactly when the wait returned it.
func TestWaitlistRace(t *testing.T) {
	var w waitlist[string]
	took := 0
	for i := range 2000 {
		id := fmt.Sprint(i)
		ctx, cancel := context.WithCancel(t.Context())
		out := openWait(ctx, &w, id, nil)
		start := make(chan struct{})
		var answered error
		var both sync.WaitGroup
		both.Go(func() { <-start; answered = w.answer(id, "yes") })
		both.Go(func() { <-start; cancel() })
		close(start)
		both.Wait()
		o := <-out
		if (answered == nil) != (o.err == nil && o.answer == "yes") {
			t.Fatalf("round %d: answer = %v, wait = %+v: they disagree", i, answered, o)
		}
		if answered == nil {
			took++
		}
	}
	t.Logf("the answer won %d of 2000", took)
}
