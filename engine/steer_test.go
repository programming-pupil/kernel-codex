package engine_test

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 12: input that comes in while a turn runs. The session keeps it
// in the turn's own buffer; here a fake buffer stands in for that.

// inbox is a fake buffer of what came in while the turn ran: the test
// puts user messages in, the turn takes them (Config.Pending). A tool runs
// in a goroutine of its own, so it has a lock.
type inbox struct {
	mu    sync.Mutex
	items []codexapi.Item
}

func (b *inbox) put(texts ...string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, text := range texts {
		b.items = append(b.items, codexapi.UserMessage(text))
	}
}

func (b *inbox) take() []codexapi.Item {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := b.items
	b.items = nil
	return items
}

func (b *inbox) left() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.items)
}

// say is an item in a few words: who said what, or which call.
func say(it codexapi.Item) string {
	switch it.Type {
	case "message":
		return it.Role + " " + it.Content[0].Text
	case "function_call":
		return "call " + it.CallID
	case "function_call_output":
		return "output " + it.CallID
	}
	return it.Type
}

func says(items []codexapi.Item) []string {
	var s []string
	for _, it := range items {
		s = append(s, say(it))
	}
	return s
}

// eventNames returns a Notify that writes down the kind of each event.
func eventNames(names *[]string) func(engine.Event) {
	var mu sync.Mutex
	return func(ev engine.Event) {
		mu.Lock()
		defer mu.Unlock()
		*names = append(*names, fmt.Sprintf("%T", ev))
	}
}

// TestRunTurnPendingBeforeRequest: the user says something more while a
// tool runs. The next request carries it, after the call and its result:
// the turn records it itself, before it sends, so it lands where the round
// ended. InputRecorded comes right before that RequestSent.
func TestRunTurnPendingBeforeRequest(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), modeltest.Answer("C 里是 7319。"))
	cfg, _ := newTurn(m)
	var b inbox
	run := cfg.RunTool
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		b.put("只要数字。") // typed while the tool runs
		return run(ctx, call)
	}
	cfg.Pending = b.take
	var events []string
	cfg.Notify = eventNames(&events)
	res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？")
	if err != nil || res.Requests != 2 {
		t.Fatalf("RunTurn = %+v, %v; want 2 requests", res, err)
	}
	got := says(m.Prompts()[1].Input)
	want := []string{"developer 需要时调用 open_box。", "user A 里有什么？", "call call_1", "output call_1", "user 只要数字。"}
	if !slices.Equal(got, want) {
		t.Errorf("request 2:\n got %q\nwant %q", got, want)
	}
	wantEvents := []string{
		"engine.RequestSent", "engine.ReplyReceived", "engine.ToolStarted", "engine.ToolDone",
		"engine.InputRecorded", "engine.RequestSent", "engine.ReplyReceived",
	}
	if !slices.Equal(events, wantEvents) {
		t.Errorf("events:\n got %q\nwant %q", events, wantEvents)
	}
}

// TestRunTurnPendingAfterAnswer: the user says something more while the
// model's final answer is on its way. The model has not seen it, so the
// turn is not over: one more request, though the reply asked for none.
// This is the third reason to send another request.
func TestRunTurnPendingAfterAnswer(t *testing.T) {
	var b inbox
	m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
		if n == 1 {
			b.put("再说一遍 B 里有什么。") // typed while the reply is on its way
			return modeltest.Answer("A 里是一张纸条。")
		}
		return modeltest.Answer("B 是空的。")
	})
	cfg, _ := newTurn(m)
	cfg.Pending = b.take
	h := newHistory()
	res, err := engine.RunTurn(context.Background(), cfg, h, "A 里有什么？")
	if err != nil {
		t.Fatal(err)
	}
	if res.Requests != 2 {
		t.Fatalf("Requests = %d, want 2; %d item(s) still waiting, never seen by the model", res.Requests, b.left())
	}
	got := says(h.ForPrompt())
	want := []string{"developer 需要时调用 open_box。", "user A 里有什么？", "assistant A 里是一张纸条。", "user 再说一遍 B 里有什么。", "assistant B 是空的。"}
	if !slices.Equal(got, want) {
		t.Errorf("history:\n got %q\nwant %q", got, want)
	}
	if res.LastMessage != "B 是空的。" {
		t.Errorf("LastMessage = %q, want the second answer", res.LastMessage)
	}
}

// TestRunTurnNoUserMessage: a turn that goes on with no message of its own
// records no empty user message; its first request ends with what came in.
func TestRunTurnNoUserMessage(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	cfg, _ := newTurn(m)
	var b inbox
	b.put("只看测试文件。")
	cfg.Pending = b.take
	h := newHistory()
	if _, err := engine.RunTurn(context.Background(), cfg, h, ""); err != nil {
		t.Fatal(err)
	}
	got := says(m.Prompts()[0].Input)
	want := []string{"developer 需要时调用 open_box。", "user 只看测试文件。"}
	if !slices.Equal(got, want) {
		t.Errorf("request 1:\n got %q\nwant %q", got, want)
	}
}

// TestRunTurnPendingOrder: two things said at once go in as two user
// messages, in the order they came.
func TestRunTurnPendingOrder(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("call_1", "A")), modeltest.Answer("好的。"))
	cfg, _ := newTurn(m)
	var b inbox
	run := cfg.RunTool
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		b.put("只要数字。", "用中文。")
		return run(ctx, call)
	}
	cfg.Pending = b.take
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 里有什么？"); err != nil {
		t.Fatal(err)
	}
	in := m.Prompts()[1].Input
	got := says(in[len(in)-3:])
	want := []string{"output call_1", "user 只要数字。", "user 用中文。"}
	if !slices.Equal(got, want) {
		t.Errorf("the end of request 2:\n got %q\nwant %q", got, want)
	}
}
