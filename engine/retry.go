package engine

import (
	"context"
	"math/rand/v2"
	"time"

	"github.com/programming-pupil/kernel-codex/model"
)

// Lesson 15: a request that failed for a reason that may pass is sent
// again, after a wait, built afresh from the history. The wait gives way
// to the turn being stopped, and to input steered in.

// Retry says when, and how often, a turn sends a failed request again.
// The zero value never does: the error ends the turn, as in Lessons 6 to
// 14.
type Retry struct {
	// Max is how many times one request may be sent again. Each new
	// request starts from zero: the next round's, or one that carries
	// input steered in while the turn waited. Codex's stream_max_retries,
	// 5 by default.
	Max int
	// Wait is how long to wait before retry n of a request, the first
	// being 1, when the server did not say. nil means Backoff.
	Wait func(n int) time.Duration
	// Offline, if set, is how long to wait before the n-th try of a
	// request whose server could not be reached (model.Offline). These
	// tries do not count against Max: they go on until the server
	// answers, or the turn is stopped. Not set, such a failure counts as
	// any other. Codex waits for the network the same way, with its
	// unbounded_connection_retries feature, on by default.
	Offline func(n int) time.Duration
}

// Backoff is 200ms before the first retry and twice as long before each
// next one, give or take a tenth: 0.2s, 0.4s, 0.8s, 1.6s, 3.2s. The tenth
// keeps clients that failed at the same moment from all coming back at the
// same moment. It is Codex's backoff (async-utils/src/backoff.rs).
func Backoff(n int) time.Duration {
	d := 200 * time.Millisecond << min(max(n-1, 0), 30)
	return time.Duration(float64(d) * (0.9 + 0.2*rand.Float64()))
}

// WaitForNetwork is 5s before the first try and twice as long before each
// next one, up to a minute: 5s, 10s, 20s, 40s, 60s, 60s… It is Codex's
// wait for a server it could not reach (core/src/responses_retry.rs).
func WaitForNetwork(n int) time.Duration {
	return min(5*time.Second<<min(max(n-1, 0), 4), time.Minute)
}

// Retrying: request N failed with Err, for a reason that may pass. The
// turn waits Wait, then sends the request again, built afresh from the
// history, as request N+1. Try counts the tries of this request, of Max.
// Offline says the server could not be reached: such tries do not count,
// Try counts them apart, and Max is 0, for there is none. Codex tells its
// clients the same with a StreamError event: "Reconnecting... 1/5", or
// "Reconnecting... waiting for network". Lesson 15.
type Retrying struct {
	N       int
	Err     error
	Try     int
	Max     int
	Offline bool
	Wait    time.Duration
}

// RetryPreempted: input came in while the turn waited to send request N
// again (Config.Preempt). It stops waiting and sends the next request at
// once, carrying the input; that request is a new one, and its tries start
// from zero. Codex cuts the wait short the same way (core/tests/suite/
// pending_input.rs: steer_during_stream_retry_skips_backoff). Lesson 15.
type RetryPreempted struct {
	N int
}

// FellBack: request N failed with Err, for a reason that may pass, and its
// retries are used up; the Model had another way to send it, and gave up
// its own for good: a WebSocket, HTTP. The request goes again the other
// way, its tries from zero. Codex warns "Falling back from WebSockets to
// HTTPS transport." Lesson 32.
type FellBack struct {
	N   int
	Err error
}

func (Retrying) isEvent()       {}
func (RetryPreempted) isEvent() {}
func (FellBack) isEvent()       {}

// tries counts the tries of a turn's current request.
type tries struct {
	again   int // retries counted against Max
	offline int // tries whose server could not be reached
}

// next says whether a request that failed with err, received just now, is
// to be sent again, and when: when the server said, if it did, or after
// the wait Retry gives. The Retrying it returns lacks only N.
func (t *tries) next(cfg Retry, err error) (Retrying, time.Time, bool) {
	v := model.Classify(err)
	now := time.Now()
	if v.Retry == model.Offline && cfg.Offline != nil {
		t.offline++
		wait := cfg.Offline(t.offline)
		return Retrying{Err: err, Try: t.offline, Offline: true, Wait: wait}, now.Add(wait), true
	}
	if v.Retry == model.Fatal || t.again >= cfg.Max {
		return Retrying{}, time.Time{}, false
	}
	t.again++
	at := v.At // the server's word, counted from when it came
	if at.IsZero() {
		wait := cfg.Wait
		if wait == nil {
			wait = Backoff
		}
		at = now.Add(wait(t.again))
	}
	return Retrying{Err: err, Try: t.again, Max: cfg.Max, Wait: max(at.Sub(now), 0)}, at, true
}

// fallBack gives up the Model's own way of sending for the other, if it
// has one (model.FallBacker), now that a request failed with err for a
// reason that may pass, and its retries are used up. It returns when to
// send the request again: when the server said, if it did; at once if it
// did not. Codex does the same for a WebSocket's request
// (handle_response_stream_error in core/src/responses_retry.rs), and also
// waits for the server's word: changing transport must not bypass it.
// Lesson 32.
func fallBack(cfg Config, err error) (time.Time, bool) {
	fb, ok := cfg.Model.(model.FallBacker)
	if !ok {
		return time.Time{}, false
	}
	v := model.Classify(err)
	if v.Retry == model.Fatal || !fb.FallBack() {
		return time.Time{}, false
	}
	return v.At, true
}

// waited says how a wait to retry ended.
type waited int

const (
	due       waited = iota // the time came
	stopped                 // ctx ended
	steeredIn               // input came in (Config.Preempt)
)

// waitUntil waits until at, until ctx ends, or until a value comes on
// preempt, whichever is first. Input that came in already wins, as it
// does over a reply's events (Lesson 14). Codex waits the same way: the
// wait is wrapped in or_cancel(&preempt) and or_cancel(&cancellation_token)
// (run_sampling_request in core/src/session/turn.rs).
func waitUntil(ctx context.Context, preempt <-chan struct{}, at time.Time) waited {
	if ctx.Err() != nil {
		return stopped
	}
	select {
	case <-preempt:
		return steeredIn
	default:
	}
	timer := time.NewTimer(time.Until(at))
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return stopped
	case <-preempt:
		return steeredIn
	case <-timer.C:
		return due
	}
}
