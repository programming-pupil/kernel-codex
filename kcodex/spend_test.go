package kcodex_test

import (
	"context"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// Lesson 89.

// ledgered is a model with a ledger of its own: each request it takes up, whose it
// was, and what it told of the cost. What it does with a request is up to
// chance: it answers, calls a tool, breaks off, fails, refuses, or writes on
// until somebody stops it.
type ledgered struct {
	r     *rand.Rand
	held  chan string // it writes, and will not end by itself: a turn, or compact
	hurry string      // the session it always comes to an end for

	mu     sync.Mutex
	ledger map[string][]string // by session: a line for each request, in order
	n      int
	calls  int
}

// take enters a request of session id for model, and returns what it cost, nil
// if it does not say. The input is the request's number: no two are the same.
func (m *ledgered) take(id, what, model string, says bool) *codexapi.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.n++
	if !says {
		m.ledger[id] = append(m.ledger[id], what+" "+model+" -")
		return nil
	}
	m.ledger[id] = append(m.ledger[id], fmt.Sprintf("%s %s %d", what, model, m.n))
	return &codexapi.Usage{InputTokens: m.n, OutputTokens: 1, TotalTokens: m.n + 1}
}

func (m *ledgered) chance(n int) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.r.IntN(n)
}

func (m *ledgered) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	id, what, says := p.Meta.SessionID, "turn", "好。"
	if p.Meta.Kind == model.KindCompaction { // Lesson 95
		what, says = "compact", "## Task\n好。"
	}
	take := func(says bool) *codexapi.Usage { return m.take(id, what, p.Model, says) }
	created, text := codexapi.Created{ResponseID: "r"}, codexapi.OutputTextDelta{ItemID: "m", Delta: "说到一半"}
	done := codexapi.OutputItemDone{Item: modeltest.Message("final_answer", says)}
	s := &ledgeredStream{ctx: ctx}
	do := m.chance(10)
	if do == 7 && id == m.hurry {
		do = 1
	}
	switch do {
	case 0:
		return nil, &codexapi.APIError{StatusCode: 503} // refused: not in the ledger
	case 1:
		s.events = []codexapi.Event{created, text} // and it breaks off
		take(false)
	case 2:
		s.events, s.end = []codexapi.Event{created, text}, &codexapi.StreamError{Event: "response.failed", Code: "server_error", Usage: take(true)}
	case 3:
		s.events, s.end = []codexapi.Event{created, text}, &codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens", Usage: take(true)}
	case 4:
		s.events = []codexapi.Event{created, done, codexapi.Completed{Usage: take(false)}}
	case 5, 6:
		m.mu.Lock()
		m.calls++
		call := modeltest.Call(fmt.Sprintf("call_%d", m.calls), "list_dir", `{"path":"."}`)
		m.mu.Unlock()
		s.events = []codexapi.Event{created, codexapi.OutputItemDone{Item: call}, codexapi.Completed{Usage: take(true)}}
	case 7:
		take(false)
		s.events, s.held, s.what = []codexapi.Event{created, text}, m.held, what
	default:
		s.events = []codexapi.Event{created, done, codexapi.Completed{Usage: take(true)}}
	}
	return s, nil
}

func (m *ledgered) Prewarm(_ context.Context, p model.Prompt) (*model.Warmed, error) {
	switch m.chance(3) {
	case 0:
		return nil, nil
	case 1:
		return &model.Warmed{Usage: m.take(p.Meta.SessionID, "warmup", p.Model, false)}, codexapi.ErrIdleTimeout
	}
	return &model.Warmed{Usage: m.take(p.Meta.SessionID, "warmup", p.Model, true)}, nil
}

type ledgeredStream struct {
	ctx    context.Context
	events []codexapi.Event
	end    error
	held   chan string // gets what
	what   string
}

func (s *ledgeredStream) Recv() (codexapi.Event, error) {
	switch {
	case len(s.events) > 0:
		ev := s.events[0]
		s.events = s.events[1:]
		return ev, nil
	case s.held != nil:
		select {
		case s.held <- s.what:
		case <-s.ctx.Done():
		}
		<-s.ctx.Done()
		return nil, s.ctx.Err()
	case s.end != nil:
		return nil, s.end
	}
	return nil, model.ErrStreamClosed
}

func (s *ledgeredStream) Close() error { return nil }

// booked are es as the ledger has them.
func booked(es []spend.Entry) []string {
	var lines []string
	for _, e := range es {
		if e.Counts == nil {
			lines = append(lines, string(e.For)+" "+e.Model+" -")
		} else {
			lines = append(lines, fmt.Sprintf("%s %s %d", e.For, e.Model, e.Counts.Input))
		}
	}
	return lines
}

// TestSpentWalk: a session runs for a while, its turns spoken over and stopped,
// its model changed, and is made short, or not, for the model may do anything
// then too, in every other session by itself (Lesson 96), and is resumed, forked and rolled back, all by chance; now and then
// another session of the Agent runs a turn next to it. After each step
// both have booked what the model has in its ledger for them, request by
// request, however it ended: none twice, none left out, none of the other's.
func TestSpentWalk(t *testing.T) {
	for seed := range uint64(30) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) { synctest.Test(t, func(t *testing.T) { spentWalk(t, seed) }) })
	}
}

func spentWalk(t *testing.T, seed uint64) {
	r := rand.New(rand.NewPCG(seed, 89))
	m := &ledgered{r: rand.New(rand.NewPCG(seed, 98)), held: make(chan string), ledger: map[string][]string{},
		n: 5000} // more than a summary takes: it is always shorter
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6.2-sol", Effort: "low", Instructions: "回答只用一句话。",
		SessionsDir: filepath.Join(t.TempDir(), "sessions"), Features: toolsAtHead}
	if seed%2 == 1 {
		cfg.ModelOverrides.AutoCompactTokenLimit = 5010 // the ledger's count is there soon
		cfg.AutoCompact.AfterTurn = int(seed % 3)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s, other := a.Start(t.Context()), a.Start(t.Context())
	m.hurry = other.ID()
	t.Cleanup(func() { a.Shutdown(context.Background()) })
	turns, did, written := 0, "", map[string]bool{} // which sessions have a file
	short, bySelf := 0, 0
	defer func() { t.Logf("made short %d times, and %d by itself", short, bySelf) }()
	check := func(s *kcodex.Session) {
		t.Helper()
		m.mu.Lock()
		want := slices.Clone(m.ledger[s.ID()])
		m.mu.Unlock()
		sum, billed := spend.Counts{}, 0
		for _, l := range want {
			var what, model string
			var n int64
			if _, err := fmt.Sscanf(l, "%s %s %d", &what, &model, &n); err == nil {
				sum.Input, sum.Output, billed = sum.Input+n, sum.Output+1, billed+1
			}
		}
		if got := s.Spent(); got.Requests() != len(want) || got.Billed != billed || got.Sum() != sum {
			t.Fatalf("after %s: %d requests, %d billed, %+v; the ledger has %d, %d, %+v", did, got.Requests(), got.Billed, got.Sum(), len(want), billed, sum)
		}
		if !written[s.ID()] {
			return // no turn yet
		}
		saved, err := rollout.LoadHistory(s.RolloutPath(), filepath.Join(filepath.Dir(s.RolloutPath()), "../../.."))
		if err != nil {
			t.Fatal(err)
		}
		// A rollback puts what it drops first.
		got := booked(spend.In(s.ID(), saved.Lines))
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Fatalf("after %s, the file has %q\nthe ledger    %q", did, got, want)
		}
	}
	for range 25 {
		switch op := r.IntN(16); {
		case op < 6:
			did = "a turn"
			both := make(chan struct{})
			if r.IntN(3) == 0 {
				did, written[other.ID()] = "two turns at once", true
				go func() { defer close(both); _, _ = other.Run(t.Context(), "你也说", nil) }()
			} else {
				close(both)
			}
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan struct{})
			go func() {
				defer close(over)
				_, _ = s.Run(ctx, "接着说", func(ev kcodex.Event) {
					if _, ok := ev.(kcodex.Compacted); ok {
						bySelf++
					}
				})
			}()
			for running := true; running; {
				select {
				case <-over:
					running = false
				case what := <-m.held:
					// What the user says does not cut a summary short: that one would
					// go on for ever.
					if r.IntN(2) == 0 || what == "compact" {
						did += ", stopped"
						stop()
					} else if err := s.Steer(t.Context(), "等等"); err != nil {
						t.Fatal(err)
					} else {
						did += ", spoken over"
					}
				}
			}
			stop()
			<-both
			turns, written[s.ID()] = turns+1, true
		case op < 8:
			did = "a warmup"
			if err := s.Prewarm(t.Context()); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		case op < 10:
			name := []string{"gpt-6.2-sol", "gpt-6-luna"}[r.IntN(2)]
			did = "a change to " + name
			if _, err := s.UpdateSettings(t.Context(), kcodex.SettingsUpdate{Model: kcodex.Value(name)}); err != nil {
				t.Fatal(err)
			}
		case turns == 0:
			continue
		case op > 13:
			did = "to make it short"
			ctx, stop := context.WithCancel(t.Context())
			over := make(chan error)
			go func() { _, err := s.Compact(ctx, "", nil); over <- err }()
			for running := true; running; {
				select {
				case err := <-over:
					if running = false; err == nil {
						short++
					} else {
						did += ": " + err.Error()
					}
				case <-m.held:
					stop()
				}
			}
			stop()
			turns++
		case op < 11:
			did = "a resume"
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s = opened(t)(a.ResumeID(t.Context(), s.ID()))
		case op < 12:
			did = "a fork"
			s = opened(t)(a.Fork(t.Context(), s.ID(), kcodex.ForkParams{Copy: r.IntN(2) == 0}))
			written[s.ID()] = true
		default:
			n := 1 + r.IntN(turns)
			did = fmt.Sprintf("a rollback of %d", n)
			s = opened(t)(a.Rollback(t.Context(), s.ID(), kcodex.RollbackParams{Turns: n}))
			turns -= n
		}
		check(s)
		check(other)
		t.Log(did)
	}
}
