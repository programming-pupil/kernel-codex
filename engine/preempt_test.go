package engine_test

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 14: input that comes in while a reply is on its way stops the
// turn waiting for that reply (Config.Preempt).

// signalBox is a fake buffer of what came in while the turn ran, with the
// signal Config.Preempt listens to: put sends a value once it has put the
// input in, take takes the value back with the input, under one lock.
type signalBox struct {
	mu      sync.Mutex
	items   []codexapi.Item
	arrived chan struct{}
}

func newSignalBox() *signalBox { return &signalBox{arrived: make(chan struct{}, 1)} }

func (b *signalBox) put(text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = append(b.items, codexapi.UserMessage(text))
	select {
	case b.arrived <- struct{}{}:
	default: // one value says it all
	}
}

func (b *signalBox) take() []codexapi.Item {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-b.arrived:
	default:
	}
	items := b.items
	b.items = nil
	return items
}

// spied is a fed model that hands the test each stream's context: the
// test sees when a stream is closed.
type spied struct {
	*fed
	ctxs chan context.Context
}

func spy(f *fed) *spied { return &spied{fed: f, ctxs: make(chan context.Context, 10)} }

func (s *spied) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	s.ctxs <- ctx
	return s.fed.Stream(ctx, p)
}

// watchAll is watch, with RequestSent, Preempted and InputRecorded too, and
// a call left behind as "aborted".
func watchAll() (func(engine.Event), chan string) {
	notify, ch := watch()
	return func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.Preempted:
			ch <- fmt.Sprintf("preempted %d kept %d", ev.N, ev.Kept)
		case engine.InputRecorded:
			ch <- "input " + say(ev.Item)
		case engine.RequestSent:
			ch <- fmt.Sprintf("request %d", ev.N)
		case engine.ToolDone:
			if ev.Aborted {
				ch <- "aborted " + ev.Call.CallID // the turn was stopped while it ran
			} else {
				notify(ev)
			}
		default:
			notify(ev)
		}
	}, ch
}

// answered reads the events of reply 2, a final answer: the item comes
// first in Streaming mode.
func answered(t *testing.T, events chan string, mode engine.ProcessMode) {
	t.Helper()
	if mode == engine.Streaming {
		expect(t, events, "item message ")
	}
	expect(t, events, "reply 2")
}

// closedSoon fails the test unless ctx ends within a second.
func closedSoon(t *testing.T, ctx context.Context, what string) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatalf("%s still open after a second", what)
	}
}

// TestPreemptStopsWaiting: the user says something while the model is
// still writing. The turn stops waiting for that reply at once: it closes
// the stream, keeps what Process says (Streaming: the commentary that
// came; AfterComplete: nothing), and sends the next request, which
// carries the input. The rest of the reply never comes.
func TestPreemptStopsWaiting(t *testing.T) {
	for _, mode := range []engine.ProcessMode{engine.Streaming, engine.AfterComplete} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			f := spy(newFed())
			cfg, _ := newTurn(f)
			cfg.Process = mode
			box := newSignalBox()
			cfg.Pending, cfg.Preempt = box.take, box.arrived
			var events chan string
			cfg.Notify, events = watchAll()
			r1 := f.reply()
			h := newHistory()
			done := make(chan error, 1)
			go func() {
				_, err := engine.RunTurn(context.Background(), cfg, h, "写一篇 600 字的文章，讲讲盒子。")
				done <- err
			}()
			expect(t, events, "request 1")
			stream1 := <-f.ctxs
			r1 <- item(modeltest.Message("commentary", "我先列个提纲。"))
			if mode == engine.Streaming {
				expect(t, events, "item message ")
			} else {
				quiet(t, events)
			}
			r2 := f.reply()
			box.put("别写了，一句话讲完。")
			kept := map[engine.ProcessMode]int{engine.Streaming: 1, engine.AfterComplete: 0}[mode]
			expect(t, events, fmt.Sprintf("preempted 1 kept %d", kept))
			closedSoon(t, stream1, "stream 1")
			expect(t, events, "input user 别写了，一句话讲完。")
			expect(t, events, "request 2")
			r2 <- item(modeltest.Message("final_answer", "盒子能装东西。"))
			r2 <- completed
			close(r2)
			answered(t, events, mode)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			want := []string{"developer 需要时调用 open_box。", "user 写一篇 600 字的文章，讲讲盒子。"}
			if mode == engine.Streaming {
				want = append(want, "assistant 我先列个提纲。")
			}
			want = append(want, "user 别写了，一句话讲完。")
			if got := says(f.prompts[1].Input); !slices.Equal(got, want) {
				t.Errorf("request 2:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// TestPreemptLetsCallsRun: in Streaming mode, a call that came before the
// input runs to the end, and its real result goes into the next request,
// before the input. Only the reading stops: the call's context is not the
// stream's. The reply's stream is closed at once, while the call still
// runs, and nothing more of it is taken up.
func TestPreemptLetsCallsRun(t *testing.T) {
	f := spy(newFed())
	cfg, ran := newTurn(f)
	cfg.Process = engine.Streaming
	box := newSignalBox()
	cfg.Pending, cfg.Preempt = box.take, box.arrived
	var events chan string
	cfg.Notify, events = watchAll()
	release := make(chan struct{})
	runTool := cfg.RunTool
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		<-release
		if err := ctx.Err(); err != nil {
			return "error: " + err.Error() // the call was stopped with the stream
		}
		return runTool(ctx, call)
	}
	r1 := f.reply()
	done := make(chan error, 1)
	go func() {
		_, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 和 B 里各有什么？")
		done <- err
	}()
	stream1 := <-f.ctxs
	r1 <- item(open("call_1", "A"))
	expect(t, events, "request 1")
	expect(t, events, "item function_call call_1")
	expect(t, events, "started call_1")
	box.put("只看 A 就行。")
	expect(t, events, "preempted 1 kept 1")
	closedSoon(t, stream1, "stream 1") // while call_1 still runs
	// Its reader may not have seen that yet, and would take what comes: once
	// it has, only one that reads on would.
	select {
	case <-f.gone:
	case <-time.After(time.Second):
		t.Fatal("stream 1 is still read a second after it was closed")
	}
	select {
	case r1 <- item(open("call_2", "B")): // the stream is closed: nobody takes it
		t.Error("call_2 was read after the input came in")
	case <-time.After(50 * time.Millisecond):
	}
	r2 := f.reply()
	close(release)
	expect(t, events, "done call_1")
	expect(t, events, "input user 只看 A 就行。")
	expect(t, events, "request 2")
	r2 <- item(modeltest.Message("final_answer", "A 里有一张纸条。"))
	r2 <- completed
	close(r2)
	answered(t, events, engine.Streaming)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	in := f.prompts[1].Input
	want := []string{"developer 需要时调用 open_box。", "user A 和 B 里各有什么？", "call call_1", "output call_1", "user 只看 A 就行。"}
	if got := says(in); !slices.Equal(got, want) {
		t.Errorf("request 2:\n got %q\nwant %q", got, want)
	}
	if out := in[3].Output; out != boxes["A"] {
		t.Errorf("call_1's result = %q, want what the tool found, %q", out, boxes["A"])
	}
	if !slices.Equal(*ran, []string{"call_1"}) {
		t.Errorf("calls run = %q, want only call_1", *ran)
	}
}

// TestPreemptOnlyWhileReceiving: input that comes in once the reply is
// whole, while its calls run, preempts nothing. It waits for the round to
// end, and goes into the next request after the results, as before
// (Lesson 12). The signal it sent is taken back with it, so the next
// request, which carries it, is not cut short.
func TestPreemptOnlyWhileReceiving(t *testing.T) {
	for _, mode := range []engine.ProcessMode{engine.Streaming, engine.AfterComplete} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			f := newFed()
			cfg, _ := newTurn(f)
			cfg.Process = mode
			box := newSignalBox()
			cfg.Pending, cfg.Preempt = box.take, box.arrived
			var events chan string
			cfg.Notify, events = watchAll()
			release := make(chan struct{})
			runTool := cfg.RunTool
			cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
				<-release
				return runTool(ctx, call)
			}
			r1 := f.reply()
			done := make(chan error, 1)
			go func() {
				_, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？")
				done <- err
			}()
			expect(t, events, "request 1")
			r1 <- item(open("call_1", "A"))
			if mode == engine.Streaming {
				expect(t, events, "item function_call call_1")
				expect(t, events, "started call_1")
			}
			r1 <- completed
			close(r1)
			expect(t, events, "reply 1")
			if mode == engine.AfterComplete {
				expect(t, events, "started call_1")
			}
			box.put("顺便看看 B。")
			quiet(t, events) // no preempted: the reply is whole
			r2 := f.reply()
			close(release)
			expect(t, events, "done call_1")
			expect(t, events, "input user 顺便看看 B。")
			expect(t, events, "request 2")
			r2 <- item(modeltest.Message("final_answer", "A 里有纸条，B 是空的。"))
			r2 <- completed
			close(r2)
			answered(t, events, mode) // not "preempted 2"
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			want := []string{"developer 需要时调用 open_box。", "user A 里有什么？", "call call_1", "output call_1", "user 顺便看看 B。"}
			if got := says(f.prompts[1].Input); !slices.Equal(got, want) {
				t.Errorf("request 2:\n got %q\nwant %q", got, want)
			}
		})
	}
}

// eager is a stream whose events are all there at once. When the turn
// takes up the first, the test makes sure the second is already waiting
// to be read, and the input has come in: both are ready together.
type eager struct {
	events []codexapi.Event
	read   chan int // how many Recv calls so far, sent on each one
}

func (e *eager) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if len(e.events) == 0 { // the request after the input: answer it
		return &eagerStream{events: []codexapi.Event{item(modeltest.Message("final_answer", "好。")), completed}}, nil
	}
	s := &eagerStream{events: e.events, read: e.read}
	e.events = nil
	return s, nil
}

type eagerStream struct {
	events []codexapi.Event
	n      int
	read   chan int
}

func (s *eagerStream) Recv() (codexapi.Event, error) {
	s.n++
	if s.read != nil {
		s.read <- s.n
	}
	if s.n > len(s.events) {
		return nil, io.EOF
	}
	return s.events[s.n-1], nil
}

func (s *eagerStream) Close() error { return nil }

// TestPreemptFirst: an event and the input are both ready when the turn
// looks; the input goes first, every time. The turn takes up no more of a
// reply the user has spoken over: here the second commentary, and
// Completed, which would start the call. A plain select picks one of the
// two at random, and fails this test about half the time it runs.
func TestPreemptFirst(t *testing.T) {
	for i := range 20 {
		read := make(chan int, 10)
		m := &eager{read: read, events: []codexapi.Event{
			item(modeltest.Message("commentary", "先看 A。")),
			item(modeltest.Message("commentary", "再看 B。")),
			item(open("call_1", "A")),
			completed,
		}}
		cfg, ran := newTurn(m)
		cfg.Process = engine.Streaming
		box := newSignalBox()
		cfg.Pending, cfg.Preempt = box.take, box.arrived
		var preempted []engine.Preempted
		cfg.Notify = func(ev engine.Event) {
			switch ev := ev.(type) {
			case engine.ItemReceived:
				if ev.N == 1 && ev.Item.Type == "message" && ev.Item.Content[0].Text == "先看 A。" {
					for n := 0; n < 3; { // Recv 3 began: event 2 is in the channel
						n = <-read
					}
					box.put("停，别看了。")
				}
			case engine.Preempted:
				preempted = append(preempted, ev)
			}
		}
		if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 和 B 里各有什么？"); err != nil {
			t.Fatal(err)
		}
		if len(preempted) != 1 || preempted[0].Kept != 1 || len(*ran) != 0 {
			t.Fatalf("run %d: preempted %+v, calls run %q; want reply 1 preempted keeping 1 item, no call run", i, preempted, *ran)
		}
	}
}
