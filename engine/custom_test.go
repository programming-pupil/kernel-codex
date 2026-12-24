package engine_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 56's tests: a call may be a custom_tool_call, its input text and
// no JSON, and the turn goes on as with a function_call.

// TestCustomCalls: a reply with both kinds of calls. Both run, the text
// comes to the tool as the model wrote it, and each is answered in its
// own kind, in order.
func TestCustomCalls(t *testing.T) {
	const text = "say \"hi\"\n\tand “bye”\n"
	for _, mode := range modes {
		t.Run(fmt.Sprint(mode), func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "note", text), open("call_2", "C")),
				modeltest.Answer("记下了。"))
			cfg, _ := newTurn(m)
			cfg.Process = mode
			run := cfg.RunTool
			var got string
			cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
				if call.Name == "note" {
					got = call.Input
					return "noted"
				}
				return run(ctx, call)
			}
			res, err := engine.RunTurn(context.Background(), cfg, newHistory(), "记一笔，再打开 C。")
			if err != nil || res.Requests != 2 {
				t.Fatalf("err %v, result %+v", err, res)
			}
			if got != text {
				t.Errorf("the tool got %q, want %q", got, text)
			}
			in := m.Prompts()[1].Input
			if got, want := types(in), "message message custom_tool_call function_call custom_tool_call_output function_call_output"; got != want {
				t.Fatalf("the second request: %s\nwant: %s", got, want)
			}
			if in[2].Input != text || in[4].CallID != "call_1" || in[4].Output != "noted" || in[5].Output != "7319" {
				t.Errorf("the second request: %+v", in)
			}
		})
	}
}

// TestCallCutOff: the server cuts the reply short in the middle of a call.
// The call comes in all the same, "incomplete", and ToolStarted may have
// been the next thing. It does not run, function or custom; it is
// answered, so that the history can be sent; the turn ends with the error
// that comes next in the stream.
func TestCallCutOff(t *testing.T) {
	half := modeltest.CustomCall("call_1", "note", "把 A 盒子")
	args := open("call_1", "A")
	args.Arguments = `{"name":"A`
	for _, call := range []codexapi.Item{half, args} {
		for _, mode := range modes {
			t.Run(call.Type+"/"+fmt.Sprint(mode), func(t *testing.T) {
				call.Status = "incomplete"
				full := &codexapi.StreamError{Event: "response.incomplete", Code: "max_output_tokens"}
				m := modeltest.New(t, modeltest.Reply{Events: []codexapi.Event{
					codexapi.Created{ResponseID: "resp_cut"}, codexapi.OutputItemDone{Item: call},
				}, End: full}, modeltest.Answer("接着说。"))
				cfg, ran := newTurn(m)
				cfg.Process = mode
				h := newHistory()
				if _, err := engine.RunTurn(context.Background(), cfg, h, "记一笔。"); !errors.Is(err, full) {
					t.Fatalf("err %v, want %v", err, full)
				}
				if len(*ran) > 0 {
					t.Errorf("ran %q: half a call", *ran)
				}
				if mode == engine.Streaming {
					items := h.ForPrompt()
					last := items[len(items)-1]
					if last.Type != call.Type+"_output" || last.Output != "error: the call was cut off before you had written all of it, and was not run" {
						t.Errorf("answered %+v", last)
					}
				} else if i := slices.IndexFunc(h.ForPrompt(), codexapi.Item.IsToolCall); i >= 0 {
					t.Errorf("the history has the call of a reply that failed")
				}
				if _, err := engine.RunTurn(context.Background(), cfg, h, "接着来。"); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

// TestCustomCallsStopped: a turn stopped while a custom tool runs and
// another waits: both are answered, each as a custom tool is.
func TestCustomCallsStopped(t *testing.T) {
	stuck := make(chan struct{})
	t.Cleanup(func() { close(stuck) })
	m := modeltest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "note", "a"), modeltest.CustomCall("call_2", "note", "b")))
	cfg, _ := newTurn(m)
	ctx, cancel := context.WithCancel(context.Background())
	cfg.RunTool = func(context.Context, codexapi.Item) string {
		cancel()
		<-stuck
		return "never"
	}
	h := newHistory()
	if _, err := engine.RunTurn(ctx, cfg, h, "记两笔。"); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	items := h.ForPrompt()
	if got, want := types(items), "message message custom_tool_call custom_tool_call custom_tool_call_output custom_tool_call_output"; got != want {
		t.Fatalf("history %s\nwant %s", got, want)
	}
	if err := modeltest.PairingError(items); err != nil {
		t.Error(err)
	}
}
