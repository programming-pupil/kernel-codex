package engine_test

import (
	"context"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// Lesson 89: one Bill for each request sent, however it ends.

// bills has cfg's bills kept, and the requests sent, and checks as the test
// ends that each request got one.
func bills(t *testing.T, cfg *engine.Config) func() []engine.Bill {
	t.Helper()
	var mu sync.Mutex
	var got []engine.Bill
	var sent, billed []int
	cfg.Billed = func(b engine.Bill) {
		mu.Lock()
		defer mu.Unlock()
		got, billed = append(got, b), append(billed, b.N)
	}
	notify := cfg.Notify
	cfg.Notify = func(ev engine.Event) {
		mu.Lock()
		switch ev := ev.(type) {
		case engine.RequestSent:
			sent = append(sent, ev.N)
		case engine.ReplyReceived:
			if len(got) == 0 || got[len(got)-1].N != ev.N {
				t.Errorf("reply %d was reported before its bill", ev.N)
			}
		}
		mu.Unlock()
		if notify != nil {
			notify(ev)
		}
	}
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()
		if !slices.Equal(sent, billed) {
			t.Errorf("requests %v were sent, %v billed", sent, billed)
		}
	})
	return func() []engine.Bill {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

func counted(input, output int) *codexapi.Usage {
	return &codexapi.Usage{InputTokens: input, OutputTokens: output, TotalTokens: input + output}
}

// TestBillEndings: what the bill of a request says, for each way it can end
// that the model decides.
func TestBillEndings(t *testing.T) {
	text := codexapi.OutputTextDelta{ItemID: "msg_1", Delta: "one two three four five"}
	hello := codexapi.OutputItemDone{Item: modeltest.Message("commentary", "one two three four five")}
	created := codexapi.Created{ResponseID: "resp_1"}
	about := tokencount.Item(hello.Item)
	for _, tt := range []struct {
		name  string
		reply modeltest.Reply
		want  engine.Bill
	}{
		{"whole", modeltest.Reply{Events: []codexapi.Event{created, hello, codexapi.Completed{Usage: counted(100, 20), ServiceTier: "fast", Searches: 2}}},
			engine.Bill{Ending: engine.Whole, Model: "m", Tier: "fast", Usage: counted(100, 20), Searches: 2, Wrote: about}},
		{"whole, and no usage", modeltest.Reply{Events: []codexapi.Event{created, hello, codexapi.Completed{}}},
			engine.Bill{Ending: engine.Whole, Model: "m", Tier: "flex", Wrote: about}},
		{"written by another model", modeltest.Reply{Events: []codexapi.Event{codexapi.ServerModel{Model: "m-2"}, created, codexapi.Completed{Usage: counted(1, 1)}}},
			engine.Bill{Ending: engine.Whole, Model: "m-2", Tier: "flex", Usage: counted(1, 1)}},
		{"cut at the output limit", modeltest.Reply{Events: []codexapi.Event{created, text},
			End: &codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens", Usage: counted(31, 200), ServiceTier: "default"}},
			engine.Bill{Ending: engine.Incomplete, Model: "m", Tier: "default", Usage: counted(31, 200), Wrote: 5}},
		{"failed on the server", modeltest.Reply{Events: []codexapi.Event{created, text, hello, text}, // hello is its first text, done
			End: &codexapi.StreamError{Event: "response.failed", Code: "server_error"}},
			engine.Bill{Ending: engine.Failed, Model: "m", Tier: "flex", Wrote: about + 5}},
		{"an error in place of a reply, over a WebSocket", modeltest.Reply{End: &codexapi.StreamError{Event: "error", Code: "rate_limit_exceeded"}},
			engine.Bill{Ending: engine.NotTaken, Model: "m", Tier: "flex"}},
		{"a status in place of a reply, over a WebSocket", modeltest.Reply{End: &codexapi.APIError{StatusCode: 400}},
			engine.Bill{Ending: engine.NotTaken, Model: "m", Tier: "flex"}},
		{"a status after it began", modeltest.Reply{Events: []codexapi.Event{created, text}, End: &codexapi.APIError{StatusCode: 500}},
			engine.Bill{Ending: engine.Failed, Model: "m", Tier: "flex", Wrote: 5}},
		{"the stream ends early", modeltest.Reply{Events: []codexapi.Event{created, text}},
			engine.Bill{Ending: engine.CutOff, Model: "m", Tier: "flex", Wrote: 5}},
		{"the stream ends in the middle of two calls", modeltest.Reply{Events: []codexapi.Event{created,
			codexapi.FunctionCallArgumentsDelta{ItemID: "fc_1", Delta: "one two three "}, codexapi.CustomToolCallInputDelta{ItemID: "ctc_1", Delta: "four five"}}},
			engine.Bill{Ending: engine.CutOff, Model: "m", Tier: "flex", Wrote: 5}},
		{"the stream goes quiet", modeltest.Reply{Events: []codexapi.Event{created}, End: codexapi.ErrIdleTimeout},
			engine.Bill{Ending: engine.CutOff, Model: "m", Tier: "flex"}},
		{"429", modeltest.Fail(&codexapi.APIError{StatusCode: 429}), engine.Bill{Ending: engine.NotTaken, Model: "m", Tier: "flex"}},
		{"504, from a server on the way", modeltest.Fail(&codexapi.APIError{StatusCode: 504}), engine.Bill{Ending: engine.CutOff, Model: "m", Tier: "flex"}},
		{"never got there", modeltest.Fail(&net.OpError{Op: "dial", Err: errors.New("no route")}), engine.Bill{Ending: engine.NotTaken, Model: "m", Tier: "flex"}},
		{"broke before the headers", modeltest.Fail(errors.New("Post …: EOF")), engine.Bill{Ending: engine.CutOff, Model: "m", Tier: "flex"}},
	} {
		for _, mode := range []engine.ProcessMode{engine.Streaming, engine.AfterComplete} {
			t.Run(tt.name+", "+map[engine.ProcessMode]string{engine.Streaming: "streaming", engine.AfterComplete: "after complete"}[mode], func(t *testing.T) {
				cfg := engine.Config{Model: modeltest.New(t, tt.reply), ModelName: "m", ServiceTier: "flex", Process: mode}
				got := bills(t, &cfg)
				_, _ = engine.RunTurn(context.Background(), cfg, newHistory(), "你好")
				want := tt.want
				want.N = 1
				if len(got()) != 1 || !sameBill(got()[0], want) {
					t.Errorf("bills %+v\nwant  %+v", got(), want)
				}
			})
		}
	}
}

func sameBill(a, b engine.Bill) bool {
	if (a.Usage == nil) != (b.Usage == nil) || a.Usage != nil && *a.Usage != *b.Usage {
		return false
	}
	a.Usage, b.Usage = nil, nil
	return a == b
}

// TestBillRetries: a reply cut short was written, and is billed; so is the
// one after it. What the server refused is not.
func TestBillRetries(t *testing.T) {
	cut := modeltest.Reply{Events: []codexapi.Event{codexapi.Created{ResponseID: "r"}, codexapi.OutputTextDelta{Delta: "one two"}}}
	m := modeltest.New(t, cut, modeltest.Fail(&codexapi.APIError{StatusCode: 500}), modeltest.Reply{Events: []codexapi.Event{codexapi.Completed{Usage: counted(7, 1)}}})
	cfg := engine.Config{Model: m, ModelName: "m", Retry: engine.Retry{Max: 5, Wait: func(int) time.Duration { return 0 }}}
	got := bills(t, &cfg)
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "你好"); err != nil {
		t.Fatal(err)
	}
	var how []string
	for _, b := range got() {
		how = append(how, string(b.Ending))
	}
	if s := strings.Join(how, ", "); s != "cut off, not taken, completed" {
		t.Errorf("bills: %s", s)
	}
}

// TestBillSpokenOver: the user speaks while the model writes. What it wrote
// is not known, unless the end of the reply is here already: then its usage
// is taken from it, though nothing else is.
func TestBillSpokenOver(t *testing.T) {
	limit := &codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens", Usage: counted(50, 9), ServiceTier: "fast"}
	for name, want := range map[string]engine.Ending{"the end is still to come": engine.SpokenOver, "the end is here, not read yet": engine.Whole,
		"the end is here, and the reply is not whole": engine.Incomplete} {
		here := want != engine.SpokenOver
		t.Run(name, func(t *testing.T) {
			f := &endingBadly{fed: newFed(), err: limit, over: make(chan struct{}, 2)}
			cfg, _ := newTurn(f)
			cfg.Process = engine.Streaming
			box := newSignalBox()
			cfg.Pending, cfg.Preempt = box.take, box.arrived
			busy, release := make(chan struct{}), make(chan struct{})
			cfg.Notify = func(ev engine.Event) {
				if it, ok := ev.(engine.ItemReceived); ok && it.N == 1 {
					close(busy) // the turn reads nothing until release
					<-release
				}
			}
			got := bills(t, &cfg)
			r1, r2 := f.reply(), f.reply()
			done := make(chan error, 1)
			go func() {
				_, err := engine.RunTurn(context.Background(), cfg, newHistory(), "写一篇文章")
				done <- err
			}()
			r1 <- codexapi.Created{ResponseID: "r"}
			r1 <- item(modeltest.Message("commentary", "one two"))
			<-busy
			r1 <- codexapi.OutputTextDelta{Delta: "three four five"}
			switch want {
			case engine.Whole:
				r1 <- codexapi.Completed{Usage: counted(50, 9), ServiceTier: "fast"}
				r1 <- codexapi.OutputTextDelta{} // taken: what came before it is in the buffer
			case engine.Incomplete:
				close(r1)
				<-f.over
			default:
				r1 <- codexapi.OutputTextDelta{}
			}
			box.put("别写了")
			close(release)
			r2 <- codexapi.Completed{Usage: counted(60, 2)}
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			b := got()
			if len(b) != 2 || b[1].Ending != engine.Whole {
				t.Fatalf("bills %+v", b)
			}
			if here && (b[0].Ending != want || b[0].Usage.Total() != 59 || b[0].Tier != "fast") {
				t.Errorf("bill 1 %+v, want what the end of the reply says", b[0])
			}
			if !here && (b[0].Ending != engine.SpokenOver || b[0].Usage != nil || b[0].Wrote != tokencount.Item(modeltest.Message("commentary", "one two"))+3) {
				t.Errorf("bill 1 %+v, want spoken over, no usage, and what came of the reply, both items", b[0])
			}
		})
	}
}

// endingBadly is fed whose streams, their channel closed, end with err; over
// hears of it once the reader has it.
type endingBadly struct {
	*fed
	err  error
	over chan struct{}
}

type endingStream struct {
	model.Stream
	m *endingBadly
}

func (m *endingBadly) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s, err := m.fed.Stream(ctx, p)
	return &endingStream{s, m}, err
}

func (s *endingStream) Recv() (codexapi.Event, error) {
	ev, err := s.Stream.Recv()
	if errors.Is(err, io.EOF) {
		err = s.m.err
	}
	return ev, err
}

func (s *endingStream) Close() error {
	s.m.over <- struct{}{}
	return s.Stream.Close()
}

// TestBillStopped: a turn stopped while the model writes does not know what
// the reply cost; one stopped while a tool runs has heard already.
func TestBillStopped(t *testing.T) {
	for _, whole := range []bool{false, true} {
		t.Run(map[bool]string{false: "while it writes", true: "while a tool runs"}[whole], func(t *testing.T) {
			f := newFed()
			cfg, _ := newTurn(f)
			cfg.Process = engine.Streaming
			started := make(chan struct{})
			cfg.RunTool = func(ctx context.Context, _ codexapi.Item) string {
				close(started)
				<-ctx.Done()
				return "stopped"
			}
			got := bills(t, &cfg)
			r1 := f.reply()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() {
				_, err := engine.RunTurn(ctx, cfg, newHistory(), "开 A")
				done <- err
			}()
			r1 <- item(open("call_1", "A"))
			<-started
			if whole {
				r1 <- codexapi.Completed{Usage: counted(50, 9)}
				for len(got()) == 0 {
					time.Sleep(time.Millisecond)
				}
			}
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			b := got()
			if len(b) != 1 || whole != (b[0].Usage != nil) || !whole && b[0].Ending != engine.Stopped {
				t.Errorf("bills %+v", b)
			}
		})
	}
}

// TestBillStoppedBeforeTheReply: the request is out, and nothing has come
// back yet: it may have been read, and is not a request that never was.
func TestBillStoppedBeforeTheReply(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cfg := engine.Config{ModelName: "m", Model: modelFunc(func(context.Context, model.Prompt) (model.Stream, error) {
		cancel()
		return nil, ctx.Err()
	})}
	got := bills(t, &cfg)
	_, _ = engine.RunTurn(ctx, cfg, newHistory(), "你好")
	if b := got(); len(b) != 1 || b[0].Ending != engine.Stopped {
		t.Errorf("bills %+v", b)
	}
}

type modelFunc func(context.Context, model.Prompt) (model.Stream, error)

func (f modelFunc) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	return f(ctx, p)
}

// ready is a model that gets ready as it is told.
type ready struct {
	modelFunc
	sent *model.Warmed
	err  error
}

func (r ready) Prewarm(context.Context, model.Prompt) (*model.Warmed, error) { return r.sent, r.err }

// TestBillWarmup: a warmup is a request as any other, if it went.
func TestBillWarmup(t *testing.T) {
	broken := errors.New("broken")
	for _, tt := range []struct {
		name string
		m    ready
		want []engine.Bill
	}{
		{"whole", ready{sent: &model.Warmed{Model: "m-2", Tier: "fast", Usage: counted(3000, 0)}}, []engine.Bill{{Ending: engine.Whole, Model: "m-2", Tier: "fast", Usage: counted(3000, 0)}}},
		{"no usage", ready{sent: &model.Warmed{}}, []engine.Bill{{Ending: engine.Whole, Model: "m", Tier: "flex"}}},
		{"broke", ready{sent: &model.Warmed{}, err: broken}, []engine.Bill{{Ending: engine.CutOff, Model: "m", Tier: "flex"}}},
		{"failed", ready{sent: &model.Warmed{Usage: counted(5, 0)}, err: &codexapi.StreamError{Event: "response.failed"}}, []engine.Bill{{Ending: engine.Failed, Model: "m", Tier: "flex", Usage: counted(5, 0)}}},
		{"none went", ready{}, nil},
		{"none was taken", ready{err: broken}, nil},
	} {
		var got []engine.Bill
		cfg := engine.Config{Model: tt.m, ModelName: "m", ServiceTier: "flex", Billed: func(b engine.Bill) { got = append(got, b) }}
		if err := engine.Prewarm(t.Context(), cfg, newHistory()); !errors.Is(err, tt.m.err) {
			t.Errorf("%s: %v", tt.name, err)
		}
		if !slices.EqualFunc(got, tt.want, sameBill) {
			t.Errorf("%s: bills %+v, want %+v", tt.name, got, tt.want)
		}
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	var got engine.Bill
	cfg := engine.Config{Model: ready{sent: &model.Warmed{}, err: broken}, Billed: func(b engine.Bill) { got = b }}
	_ = engine.Prewarm(stopped, cfg, newHistory())
	if got.Ending != engine.Stopped {
		t.Errorf("stopped: %+v", got)
	}
}
