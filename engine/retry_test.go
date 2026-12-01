package engine_test

import (
	"context"
	"errors"
	"fmt"
	"net"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// quick is a Retry for tests: five tries, a millisecond apart.
var quick = engine.Retry{Max: 5, Wait: func(int) time.Duration { return time.Millisecond }}

// cutAfter is a reply cut short after its items: no Completed.
func cutAfter(items ...codexapi.Item) modeltest.Reply {
	r := modeltest.Items(items...)
	r.Events = r.Events[:len(r.Events)-1]
	return r
}

// timeline returns a Notify that writes down a line for the events about
// requests and retries.
func timeline(lines *[]string) func(engine.Event) {
	var mu sync.Mutex
	return func(ev engine.Event) {
		mu.Lock()
		defer mu.Unlock()
		switch ev := ev.(type) {
		case engine.RequestSent:
			*lines = append(*lines, fmt.Sprintf("request %d", ev.N))
		case engine.Retrying:
			if ev.Offline {
				*lines = append(*lines, fmt.Sprintf("offline %d after request %d", ev.Try, ev.N))
			} else {
				*lines = append(*lines, fmt.Sprintf("retry %d/%d after request %d", ev.Try, ev.Max, ev.N))
			}
		case engine.RetryPreempted:
			*lines = append(*lines, fmt.Sprintf("wait after request %d preempted", ev.N))
		case engine.ReplyReceived:
			*lines = append(*lines, fmt.Sprintf("reply %d", ev.N))
		}
	}
}

// TestRetryTransient: a stream cut short, a stream gone quiet, a 500, a
// rate limit inside the stream, a connection that dropped: each is sent
// again, and the second try answers.
func TestRetryTransient(t *testing.T) {
	tests := []struct {
		name  string
		first modeltest.Reply
	}{
		{"cut short", cutAfter()},
		{"gone quiet", modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "resp_1"}}, End: codexapi.ErrIdleTimeout}},
		{"500", modeltest.Fail(&codexapi.APIError{StatusCode: 500, Code: "server_error"})},
		{"rate limit in the stream", modeltest.Reply{End: &codexapi.StreamError{Event: "response.failed", Code: "rate_limit_exceeded"}}},
		{"connection dropped", modeltest.Fail(fmt.Errorf("Post %q: %w", "…/responses", errors.New("EOF")))},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, tt.first, modeltest.Answer("7319"))
			cfg, _ := newTurn(m)
			cfg.Retry = quick
			var lines []string
			cfg.Notify = timeline(&lines)
			res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
			if err != nil || res.LastMessage != "7319" || res.Requests != 2 {
				t.Fatalf("RunTurn = %+v, %v; want the answer, after 2 requests", res, err)
			}
			want := []string{"request 1", "retry 1/5 after request 1", "request 2", "reply 2"}
			if !slices.Equal(lines, want) {
				t.Errorf("timeline:\n got  %q\n want %q", lines, want)
			}
			if p := m.Prompts(); !slices.EqualFunc(p[0].Input, p[1].Input, sameItem) {
				t.Errorf("request 2 is not request 1 again:\n%s\n%s", types(p[0].Input), types(p[1].Input))
			}
		})
	}
}

// TestRetryFatal: sending these again cannot help, so the turn ends at the
// first, with the error as it came, and no Retrying.
func TestRetryFatal(t *testing.T) {
	for _, err := range []error{
		&codexapi.APIError{StatusCode: 429, Code: "insufficient_quota", Message: "You exceeded your current quota."},
		&codexapi.APIError{StatusCode: 400, Code: "context_length_exceeded", Message: "Your input exceeds the context window of this model."},
		&codexapi.APIError{StatusCode: 401, Code: "invalid_api_key", Message: "Incorrect API key provided."},
		&codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Rate limit reached."}, // the server does not say when
		&codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens"},
	} {
		t.Run(err.Error(), func(t *testing.T) {
			m := modeltest.New(t, modeltest.Reply{Err: errOrNil(err, true), End: errOrNil(err, false)})
			cfg, _ := newTurn(m)
			cfg.Retry = quick
			var lines []string
			cfg.Notify = timeline(&lines)
			res, got := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
			if !errors.Is(got, err) || res.Requests != 1 {
				t.Fatalf("RunTurn = %+v, %v; want %v after 1 request", res, got, err)
			}
			if !slices.Equal(lines, []string{"request 1"}) {
				t.Errorf("timeline = %q, want only request 1", lines)
			}
		})
	}
}

// errOrNil places err where it comes from: an HTTP status before any
// reply (Stream), anything else inside the stream (Recv).
func errOrNil(err error, beforeReply bool) error {
	var ae *codexapi.APIError
	if errors.As(err, &ae) == beforeReply {
		return err
	}
	return nil
}

// TestRetryGivesUp: a request that fails every time is tried Max times
// more, then the turn ends with its error.
func TestRetryGivesUp(t *testing.T) {
	m := modeltest.New(t, cutAfter(), cutAfter(), cutAfter())
	cfg, _ := newTurn(m)
	cfg.Retry = engine.Retry{Max: 2, Wait: quick.Wait}
	var lines []string
	cfg.Notify = timeline(&lines)
	res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
	if !errors.Is(err, model.ErrStreamClosed) || res.Requests != 3 {
		t.Fatalf("RunTurn = %+v, %v; want ErrStreamClosed after 3 requests", res, err)
	}
	want := []string{"request 1", "retry 1/2 after request 1", "request 2", "retry 2/2 after request 2", "request 3"}
	if !slices.Equal(lines, want) {
		t.Errorf("timeline:\n got  %q\n want %q", lines, want)
	}
}

// TestRetryWaits: with no word from the server, the wait before retry n is
// Retry.Wait(n); the tries of each new request count from 1 again. When
// the server says when, the turn waits until then, and Wait is not asked.
func TestRetryWaits(t *testing.T) {
	t.Run("backoff", func(t *testing.T) {
		m := modeltest.New(t, cutAfter(), cutAfter(), modeltest.Calls(open("call_1", "C")),
			cutAfter(), modeltest.Answer("7319"))
		cfg, _ := newTurn(m)
		var asked []int
		cfg.Retry = engine.Retry{Max: 5, Wait: func(n int) time.Duration {
			asked = append(asked, n)
			return time.Duration(n) * time.Millisecond
		}}
		if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？"); err != nil {
			t.Fatal(err)
		}
		if want := []int{1, 2, 1}; !slices.Equal(asked, want) {
			t.Errorf("Wait was asked for %v, want %v", asked, want)
		}
	})
	t.Run("the server says when", func(t *testing.T) {
		retryAt := time.Now().Add(150 * time.Millisecond)
		limited := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", Message: "Rate limit reached.", RetryAt: retryAt}
		m := modeltest.New(t, modeltest.Fail(limited), modeltest.Answer("7319"))
		cfg, _ := newTurn(m)
		cfg.Retry = engine.Retry{Max: 5, Wait: func(int) time.Duration {
			t.Error("Wait asked, though the server said when")
			return 0
		}}
		var said engine.Retrying
		cfg.Notify = func(ev engine.Event) {
			if r, ok := ev.(engine.Retrying); ok {
				said = r
			}
		}
		if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？"); err != nil {
			t.Fatal(err)
		}
		if now := time.Now(); now.Before(retryAt) {
			t.Errorf("request 2 went out %v before the time the server said", retryAt.Sub(now))
		}
		if said.Wait < 100*time.Millisecond || said.Wait > 150*time.Millisecond {
			t.Errorf("Retrying.Wait = %v, want about 150ms", said.Wait)
		}
	})
}

// TestBackoff: 0.2s, doubling, give or take a tenth; the network, 5s
// doubling up to a minute.
func TestBackoff(t *testing.T) {
	for n, base := range []time.Duration{200, 400, 800, 1600, 3200} {
		base *= time.Millisecond
		for range 20 {
			if d := engine.Backoff(n + 1); d < base*9/10 || d > base*11/10 {
				t.Fatalf("Backoff(%d) = %v, want %v ± 10%%", n+1, d, base)
			}
		}
	}
	var got []time.Duration
	for n := 1; n <= 7; n++ {
		got = append(got, engine.WaitForNetwork(n))
	}
	want := []time.Duration{5, 10, 20, 40, 60, 60, 60}
	for i := range want {
		want[i] *= time.Second
	}
	if !slices.Equal(got, want) {
		t.Errorf("WaitForNetwork(1…7) = %v, want %v", got, want)
	}
}

// TestRetryFromHistory: request 1 is cut short after a call. In
// AfterComplete mode nothing was kept, and request 2 is request 1 again.
// In Streaming mode the call ran and is recorded with its result, and
// request 2 carries both: the model goes on from there, and the tool runs
// once, not twice.
func TestRetryFromHistory(t *testing.T) {
	tests := []struct {
		mode    engine.ProcessMode
		script  []modeltest.Reply
		second  string // request 2's input after request 1's
		ran     int
		answers int
	}{
		{engine.AfterComplete,
			[]modeltest.Reply{cutAfter(open("call_1", "C")), modeltest.Calls(open("call_2", "C")), modeltest.Answer("7319")},
			"", 1, 3},
		{engine.Streaming,
			[]modeltest.Reply{cutAfter(open("call_1", "C")), modeltest.Answer("7319")},
			"function_call function_call_output", 1, 2},
	}
	for _, tt := range tests {
		t.Run(tt.mode.String(), func(t *testing.T) {
			m := modeltest.New(t, tt.script...)
			cfg, ran := newTurn(m)
			cfg.Process = tt.mode
			cfg.Retry = quick
			res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
			if err != nil || res.LastMessage != "7319" || res.Requests != tt.answers {
				t.Fatalf("RunTurn = %+v, %v; want the answer after %d requests", res, err, tt.answers)
			}
			p := m.Prompts()
			first, second := p[0].Input, p[1].Input
			if !slices.EqualFunc(first, second[:len(first)], sameItem) {
				t.Fatalf("request 2 does not start with request 1's input")
			}
			if got := types(second[len(first):]); got != tt.second {
				t.Errorf("request 2 adds %q to request 1, want %q", got, tt.second)
			}
			if len(*ran) != tt.ran {
				t.Errorf("the tool ran %d times (%v), want %d", len(*ran), *ran, tt.ran)
			}
		})
	}
}

// dialFailed is the error of a server nobody answers for.
var dialFailed = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connect: connection refused")}

// TestRetryOffline: while the server cannot be reached, the turn waits for
// the network, as long as it takes; those tries do not count against Max.
// Without Retry.Offline they count as any other.
func TestRetryOffline(t *testing.T) {
	down := modeltest.Fail(dialFailed)
	t.Run("waits for the network", func(t *testing.T) {
		m := modeltest.New(t, down, down, down, cutAfter(), modeltest.Answer("7319"))
		cfg, _ := newTurn(m)
		var waits []int
		cfg.Retry = engine.Retry{Max: 1, Wait: quick.Wait, Offline: func(n int) time.Duration {
			waits = append(waits, n)
			return time.Millisecond
		}}
		var lines []string
		cfg.Notify = timeline(&lines)
		res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
		if err != nil || res.Requests != 5 {
			t.Fatalf("RunTurn = %+v, %v; want the answer after 5 requests", res, err)
		}
		want := []string{"request 1", "offline 1 after request 1", "request 2", "offline 2 after request 2",
			"request 3", "offline 3 after request 3", "request 4", "retry 1/1 after request 4", "request 5", "reply 5"}
		if !slices.Equal(lines, want) {
			t.Errorf("timeline:\n got  %q\n want %q", lines, want)
		}
		if !slices.Equal(waits, []int{1, 2, 3}) {
			t.Errorf("Offline was asked for %v, want [1 2 3]", waits)
		}
	})
	t.Run("counted when Offline is not set", func(t *testing.T) {
		m := modeltest.New(t, down, down)
		cfg, _ := newTurn(m)
		cfg.Retry = engine.Retry{Max: 1, Wait: quick.Wait}
		res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "C 盒子里是什么？")
		if !errors.Is(err, dialFailed) || res.Requests != 2 {
			t.Fatalf("RunTurn = %+v, %v; want the dial error after 2 requests", res, err)
		}
	})
}

// TestRetryWaitStopped: the turn is stopped while it waits a minute, as the
// server said: it returns at once, sending nothing more.
func TestRetryWaitStopped(t *testing.T) {
	limited := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", RetryAt: time.Now().Add(time.Minute)}
	m := modeltest.New(t, modeltest.Fail(limited))
	cfg, _ := newTurn(m)
	cfg.Retry = quick
	ctx, cancel := context.WithCancel(context.Background())
	cfg.Notify = func(ev engine.Event) {
		if _, ok := ev.(engine.Retrying); ok {
			time.AfterFunc(50*time.Millisecond, cancel) // the user stops the turn
		}
	}
	start := time.Now()
	res, err := engine.RunTurn(ctx, cfg, newHistory(), "C 盒子里是什么？")
	if !errors.Is(err, context.Canceled) || res.Requests != 1 {
		t.Fatalf("RunTurn = %+v, %v; want context.Canceled after 1 request", res, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("RunTurn took %v: it waited instead of stopping", d)
	}
}

// TestRetryWaitPreempted: the server said to wait a minute; the user says
// something after 50ms. The turn stops waiting and sends request 2 at once,
// carrying what the user said. Request 2 is a new request: its tries start
// from 1 again.
func TestRetryWaitPreempted(t *testing.T) {
	limited := &codexapi.APIError{StatusCode: 429, Code: "rate_limit_exceeded", RetryAt: time.Now().Add(time.Minute)}
	m := modeltest.New(t, modeltest.Fail(limited), cutAfter(), modeltest.Answer("7319"))
	box := newSignalBox()
	cfg, _ := newTurn(m)
	cfg.Retry = engine.Retry{Max: 1, Wait: quick.Wait}
	cfg.Pending, cfg.Preempt = box.take, box.arrived
	var lines []string
	note := timeline(&lines)
	cfg.Notify = func(ev engine.Event) {
		note(ev)
		if r, ok := ev.(engine.Retrying); ok && r.N == 1 {
			time.AfterFunc(50*time.Millisecond, func() { box.put("算了，直接告诉我 C 盒子里的数字。") })
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	start := time.Now()
	res, err := engine.RunTurn(ctx, cfg, newHistory(), "C 盒子里是什么？")
	if err != nil || res.LastMessage != "7319" {
		t.Fatalf("RunTurn = %+v, %v; want the answer", res, err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("RunTurn took %v: it waited out the minute", d)
	}
	want := []string{"request 1", "retry 1/1 after request 1", "wait after request 1 preempted",
		"request 2", "retry 1/1 after request 2", "request 3", "reply 3"}
	if !slices.Equal(lines, want) {
		t.Errorf("timeline:\n got  %q\n want %q", lines, want)
	}
	if got := says(m.Prompts()[1].Input); got[len(got)-1] != "user 算了，直接告诉我 C 盒子里的数字。" {
		t.Errorf("request 2 ends with %q, want what the user said", got[len(got)-1])
	}
}
