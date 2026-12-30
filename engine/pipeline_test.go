package engine_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 13's tests: a reply's calls start as they come in (Streaming),
// and their results still go in after the reply, in the order of the
// calls.

// fed is a fake model whose replies the test writes an event at a time:
// each request takes the next channel of replies, and its stream gives
// what the test sends, io.EOF once the test closes the channel.
type fed struct {
	replies chan chan codexapi.Event
	gone    chan struct{} // a stream's reader has seen that it is closed
	mu      sync.Mutex
	prompts []model.Prompt
}

func newFed() *fed {
	return &fed{replies: make(chan chan codexapi.Event, 10), gone: make(chan struct{}, 10)}
}

// reply opens the stream of the next request.
func (f *fed) reply() chan codexapi.Event {
	ch := make(chan codexapi.Event)
	f.replies <- ch
	return ch
}

func (f *fed) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	if err := modeltest.PairingError(p.Input); err != nil {
		return nil, err
	}
	f.mu.Lock()
	f.prompts = append(f.prompts, p)
	f.mu.Unlock()
	select {
	case ch := <-f.replies:
		return &fedStream{ctx: ctx, ch: ch, gone: f.gone}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type fedStream struct {
	ctx  context.Context
	ch   chan codexapi.Event
	gone chan struct{}
}

func (s *fedStream) Recv() (codexapi.Event, error) {
	select {
	case ev, ok := <-s.ch:
		if !ok {
			return nil, io.EOF
		}
		return ev, nil
	case <-s.ctx.Done():
		select {
		case s.gone <- struct{}{}:
		default:
		}
		return nil, s.ctx.Err()
	}
}

func (s *fedStream) Close() error { return nil }

func item(it codexapi.Item) codexapi.Event { return codexapi.OutputItemDone{Item: it} }

var completed = codexapi.Completed{ResponseID: "resp_fed"}

// watch returns a Notify that sends each event, as a line, down the
// channel it returns, for the test's goroutine to read.
func watch() (func(engine.Event), chan string) {
	ch := make(chan string, 100)
	return func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.ItemReceived:
			ch <- "item " + ev.Item.Type + " " + ev.Item.CallID
		case engine.ReplyReceived:
			ch <- fmt.Sprintf("reply %d", ev.N)
		case engine.ToolStarted:
			ch <- "started " + ev.Call.CallID
		case engine.ToolDone:
			ch <- "done " + ev.Call.CallID
		}
	}, ch
}

// expect reads the next event line, and fails the test unless it is want.
func expect(t *testing.T, ch chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Fatalf("event %q, want %q", got, want)
		}
	case <-time.After(2 * time.Second):
		t.Fatalf("no event in 2s, want %q", want)
	}
}

// quiet fails the test if an event comes within 50ms.
func quiet(t *testing.T, ch chan string) {
	t.Helper()
	select {
	case got := <-ch:
		t.Fatalf("event %q, want none yet", got)
	case <-time.After(50 * time.Millisecond):
	}
}

// TestStreamingStartsEarly: in Streaming mode a call starts the moment it
// comes in, and is reported done the moment it is, while the model is
// still writing: here, before the next item comes, and before Completed.
// In AfterComplete mode nothing runs until the reply is whole.
func TestStreamingStartsEarly(t *testing.T) {
	for _, mode := range []engine.ProcessMode{engine.Streaming, engine.AfterComplete} {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			f := newFed()
			cfg, _ := newTurn(f)
			cfg.Process = mode
			var events chan string
			cfg.Notify, events = watch()
			r1 := f.reply()
			done := make(chan error, 1)
			go func() {
				_, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 和 B 里各有什么？")
				done <- err
			}()
			r1 <- item(open("call_1", "A"))
			if mode == engine.Streaming {
				expect(t, events, "item function_call call_1")
				expect(t, events, "started call_1")
				expect(t, events, "done call_1")
			} else {
				quiet(t, events)
			}
			r1 <- item(open("call_2", "B"))
			if mode == engine.Streaming {
				expect(t, events, "item function_call call_2")
				expect(t, events, "started call_2")
				expect(t, events, "done call_2")
			} else {
				quiet(t, events)
			}
			r2 := f.reply()
			r1 <- completed
			close(r1)
			expect(t, events, "reply 1")
			if mode == engine.AfterComplete {
				for _, e := range []string{"started call_1", "done call_1", "started call_2", "done call_2"} {
					expect(t, events, e)
				}
			}
			r2 <- item(modeltest.Message("final_answer", "A 里有纸条，B 是空的。"))
			r2 <- completed
			close(r2)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestStreamingResultsInCallOrder: as items come in, they are recorded at
// once, the calls among them too; their results wait until the reply is
// whole, and go in in the order of the calls, after all of its items.
func TestStreamingResultsInCallOrder(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "三个都打开。"),
			open("call_a", "A"), open("call_b", "B"), open("call_x", "X")),
		modeltest.Answer("A 里有纸条，B 是空的，没有 X。"),
	)
	cfg, _ := newTurn(m)
	cfg.Process = engine.Streaming
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "打开 A、B、X。"); err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range m.Prompts()[1].Input[2:] {
		got = append(got, it.Type+" "+it.CallID)
	}
	want := []string{"message ", "function_call call_a", "function_call call_b", "function_call call_x",
		"function_call_output call_a", "function_call_output call_b", "function_call_output call_x"}
	if !slices.Equal(got, want) {
		t.Fatalf("request 2 after the user's message:\n got %q\nwant %q", got, want)
	}
}

// TestStreamingCutShort: the reply is cut short after a call. In
// AfterComplete mode the call never starts, and nothing of the reply is
// recorded. In Streaming mode the call started before the cut: it stays in
// the history with its result, so the model will know it ran. Either way
// the turn ends with the error, and the history is good to send.
func TestStreamingCutShort(t *testing.T) {
	for _, tt := range []struct {
		mode    engine.ProcessMode
		history string
		started []string
	}{
		{engine.AfterComplete, "message message function_call function_call_output", []string{"call_1"}},
		{engine.Streaming, "message message function_call function_call_output function_call function_call_output",
			[]string{"call_1", "call_cut"}},
	} {
		t.Run(fmt.Sprint(tt.mode), func(t *testing.T) {
			cut := modeltest.Reply{Events: []codexapi.Event{ // no Completed
				codexapi.Created{ResponseID: "resp_cut"},
				codexapi.OutputItemDone{Item: open("call_cut", "C")},
			}}
			m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), cut, modeltest.Answer("接着说。"))
			cfg, _ := newTurn(m)
			cfg.Process = tt.mode
			var started []string
			cfg.Notify = func(ev engine.Event) {
				if ev, ok := ev.(engine.ToolStarted); ok {
					started = append(started, ev.Call.CallID)
				}
			}
			h := newHistory()
			res, err := engine.RunTurn(context.Background(), cfg, h, "先打开 A 盒子。")
			if !errors.Is(err, model.ErrStreamClosed) || res.Requests != 2 {
				t.Fatalf("err %v, result %+v", err, res)
			}
			if got := types(h.ForPrompt()); got != tt.history {
				t.Fatalf("history after the error: %s\nwant: %s\n(started %q)", got, tt.history, started)
			}
			if !slices.Equal(started, tt.started) {
				t.Errorf("started %q, want %q", started, tt.started)
			}
			if _, err := engine.RunTurn(context.Background(), cfg, h, "接着找。"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestStreamingStopped: the turn is stopped while the reply is still
// coming: call_1 runs and does not heed ctx; call_2 came in and waits for
// it. RunTurn returns at once; call_1 gets "aborted by user after N.Ns",
// call_2, which never started, "aborted before dispatch".
func TestStreamingStopped(t *testing.T) {
	f := newFed()
	cfg, _ := newTurn(f)
	cfg.Process = engine.Streaming
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	cfg.RunTool = func(context.Context, codexapi.Item) string {
		<-stuck
		return "never"
	}
	var events chan string
	cfg.Notify, events = watch()
	ctx, cancel := context.WithCancel(context.Background())
	h := newHistory()
	r1 := f.reply()
	done := make(chan error, 1)
	go func() {
		_, err := engine.RunTurn(ctx, cfg, h, "A 和 B 里各有什么？")
		done <- err
	}()
	r1 <- item(open("call_1", "A"))
	r1 <- item(open("call_2", "B"))
	expect(t, events, "item function_call call_1")
	expect(t, events, "started call_1")
	expect(t, events, "item function_call call_2")
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("RunTurn: still running a second after the turn was stopped")
	}
	items := h.ForPrompt()
	if err := modeltest.PairingError(items); err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, it := range items {
		if it.Type == "function_call_output" {
			out[it.CallID] = it.Output
		}
	}
	if !regexp.MustCompile(`^aborted by user after [0-9]+\.[0-9]s$`).MatchString(out["call_1"]) ||
		out["call_2"] != "aborted before dispatch" {
		t.Errorf("results %q", out)
	}
}

// TestStreamingNoIdleTimeout: a real stream, with an idle timeout of
// 500ms, and a tool that takes 700ms. The server goes on sending while the
// tool runs: the stream must not time out, since the turn reads it in a
// goroutine of its own (model.Feed), whatever the tool does. An event
// comes every 60ms, far within the timeout: a busy machine may be late
// with one.
func TestStreamingNoIdleTimeout(t *testing.T) {
	delta := `{"type":"response.output_text.delta","item_id":"msg_1","delta":"…"}`
	srv := sseServer(t, slices.Concat([]string{
		`{"type":"response.output_item.done","item":{"type":"function_call","call_id":"call_1","name":"open_box","arguments":"{\"name\":\"A\"}"}}`,
	}, slices.Repeat([]string{delta}, 11), []string{
		`{"type":"response.completed","response":{"id":"resp_1"}}`,
	}), `{"type":"response.output_item.done","item":{"type":"message","role":"assistant","phase":"final_answer","content":[{"type":"output_text","text":"纸条。"}]}}`)
	cfg, _ := newTurn(model.Streaming{Client: &codexapi.Client{BaseURL: srv, APIKey: "test-key", IdleTimeout: 500 * time.Millisecond}})
	cfg.Process = engine.Streaming
	run := cfg.RunTool
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		time.Sleep(700 * time.Millisecond)
		return run(ctx, call)
	}
	res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？")
	if err != nil {
		t.Fatal(err)
	}
	if res.LastMessage != "纸条。" {
		t.Errorf("answer %q", res.LastMessage)
	}
}

// sseServer serves two replies: first's events, one every 60ms, then a
// reply with the item second and Completed. It returns the base URL.
func sseServer(t *testing.T, first []string, second string) string {
	t.Helper()
	var mu sync.Mutex
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		n++
		k := n
		mu.Unlock()
		events := first
		if k > 1 {
			events = []string{second, `{"type":"response.completed","response":{"id":"resp_2"}}`}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		for _, ev := range events {
			_, _ = io.WriteString(w, "data: "+ev+"\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(60 * time.Millisecond)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}
