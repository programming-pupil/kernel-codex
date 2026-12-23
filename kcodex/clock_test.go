package kcodex_test

import (
	"context"
	"errors"
	"net"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 17: the facade's waits are Codex's, measured in seconds and
// minutes: 5s, 10s… up to a minute for a network that is down, 0.2s,
// 0.4s… before each retry. The tests of the engine shrink them to a
// millisecond, so the defaults themselves were never run. Inside a
// synctest bubble the clock is fake: it moves only when every goroutine
// in the bubble is blocked, straight to the next timer. Three minutes of
// waiting take no time, and come out exact. Codex runs its time-bound
// tests on a paused clock the same way (#[tokio::test(start_paused =
// true)]).
//
// The bubble holds only goroutines and channels: a goroutine blocked on
// the network does not count as blocked, and the clock stands still. So
// these tests use modeltest, behind the interface, not apitest.

// stamps answers with replies, and notes the fake time of every request.
func stamps(t *testing.T, at *[]time.Time, reply func(n int) modeltest.Reply) kcodex.Model {
	return modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		*at = append(*at, time.Now())
		return reply(n)
	})
}

func gaps(at []time.Time) []time.Duration {
	var d []time.Duration
	for i := 1; i < len(at); i++ {
		d = append(d, at[i].Sub(at[i-1]))
	}
	return d
}

func newAgent(t *testing.T, m kcodex.Model, tools ...kcodex.Tool) *kcodex.Session {
	t.Helper()
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: tools})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(context.Background())
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// The network is down for six tries: the facade waits 5s, 10s, 20s, 40s,
// 60s, 60s, as Codex does, and these tries do not use up the retries.
func TestWaitForNetworkDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var at []time.Time
		down := &net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}
		s := newAgent(t, stamps(t, &at, func(n int) modeltest.Reply {
			if n <= 6 {
				return modeltest.Fail(down)
			}
			return modeltest.Answer("网络好了。")
		}))
		start := time.Now()
		res, err := s.Run(context.Background(), "在吗", nil)
		if err != nil || res.Requests != 7 {
			t.Fatalf("Run = %+v, %v", res, err)
		}
		want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second,
			40 * time.Second, time.Minute, time.Minute}
		if got := gaps(at); !equal(got, want) {
			t.Errorf("waits = %v, want %v", got, want)
		}
		if d := time.Since(start); d != 195*time.Second {
			t.Errorf("the turn took %v of fake time, want 3m15s", d)
		}
	})
}

func equal(a, b []time.Duration) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The server fails six times: the facade retries five times, after
// 0.2s, 0.4s, 0.8s, 1.6s, 3.2s, give or take a tenth, then gives up.
func TestBackoffDefault(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var at []time.Time
		s := newAgent(t, stamps(t, &at, func(int) modeltest.Reply {
			return modeltest.Fail(&codexapi.APIError{StatusCode: 500, Type: "server_error", Message: "oops"})
		}))
		_, err := s.Run(context.Background(), "在吗", nil)
		var ae *codexapi.APIError
		if !errors.As(err, &ae) || len(at) != 1+kcodex.DefaultMaxRetries {
			t.Fatalf("err = %v after %d requests", err, len(at))
		}
		base := 200 * time.Millisecond
		for i, d := range gaps(at) {
			if lo, hi := base*9/10, base*11/10; d < lo || d > hi {
				t.Errorf("wait %d = %v, want %v to %v", i+1, d, lo, hi)
			}
			base *= 2
		}
	})
}

// Something that pays no heed to being stopped. A tool is let go at once:
// its goroutine may run on, the turn does not wait for it. A turn stuck
// where it cannot be stopped (here, in a model that ignores its context)
// gets the session's 100ms, not a moment more; then it is dropped and
// the turn ends interrupted all the same (Lesson 11).
func TestInterruptGrace(t *testing.T) {
	for _, c := range []struct {
		name string
		want time.Duration
	}{{"deaf tool", 0}, {"deaf model", 100 * time.Millisecond}} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				started, release := make(chan struct{}), make(chan struct{})
				defer close(release) // let it go at the end, or the bubble never empties
				deaf := tools.New(codexapi.FunctionTool("deaf", "不听停的工具", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
					func(context.Context, struct{}) (string, error) {
						close(started)
						<-release // ctx ends: the tool goes on regardless
						return "做完了", nil
					})
				var m kcodex.Model = deafModel{started, release}
				if c.name == "deaf tool" {
					m = modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "deaf", `{}`)))
				}
				s := newAgent(t, m, deaf)
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() {
					_, err := s.Run(ctx, "跑一下", nil)
					done <- err
				}()
				<-started
				stopped := time.Now()
				cancel()
				if err := <-done; !errors.Is(err, kcodex.ErrInterrupted) {
					t.Fatalf("err = %v", err)
				}
				if d := time.Since(stopped); d != c.want {
					t.Errorf("stopping took %v, want %v", d, c.want)
				}
			})
		})
	}
}

// deafModel is a model call stuck where its context does not reach.
type deafModel struct{ started, release chan struct{} }

func (m deafModel) Stream(context.Context, model.Prompt) (model.Stream, error) {
	close(m.started)
	<-m.release
	return nil, errors.New("too late")
}

// When the bubble's test ends, every goroutine started inside it must be
// gone, or synctest fails the test and prints the one left behind. That
// makes it a leak check for free: after Close, nothing of the session may
// still run, whether its turn ended, was still waiting for a reply, or had
// a tool running that stops only when told to.
func TestCloseLeavesNothing(t *testing.T) {
	for _, c := range []struct {
		name string
		tool string // the tool the model calls first
		act  func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, started <-chan struct{})
	}{
		{"after a turn", "note", func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, _ <-chan struct{}) {
			g.Open()
			if _, err := s.Run(context.Background(), "读一下", nil); err != nil {
				t.Fatal(err)
			}
		}},
		{"mid-reply", "note", func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, _ <-chan struct{}) {
			go func() { _, _ = s.Run(context.Background(), "读一下", nil) }()
			g.Wait(t) // Close while the reply waits at the gate
		}},
		{"tool running", "wait", func(t *testing.T, s *kcodex.Session, g *modeltest.Gate, started <-chan struct{}) {
			g.Open()
			go func() { _, _ = s.Run(context.Background(), "等一下", nil) }()
			<-started // Close while the tool runs
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g, started := modeltest.NewGate(), make(chan struct{})
				m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
					if n == 1 {
						return modeltest.Calls(modeltest.Call("c1", c.tool, `{}`)).Hold(2, g)
					}
					return modeltest.Answer("好了。")
				})
				note := tools.New(codexapi.FunctionTool("note", "记一笔", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
					func(context.Context, struct{}) (string, error) { return "记下了", nil })
				wait := tools.New(codexapi.FunctionTool("wait", "等到叫停", []byte(`{"type":"object","properties":{},"additionalProperties":false}`)),
					func(ctx context.Context, _ struct{}) (string, error) {
						close(started)
						<-ctx.Done()
						return "停了", nil
					})
				a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{note, wait}})
				if err != nil {
					t.Fatal(err)
				}
				s := a.Start(context.Background())
				c.act(t, s, g, started)
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			})
		})
	}
}
