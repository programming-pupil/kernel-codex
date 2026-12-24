package engine_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAbortWaitsForFinishers: the turn is stopped while two calls run.
// send_email finishes on cancellation: the turn waits for its own words,
// which say how far it got. lookup does not, and never returns: it gets
// the generic words, and the turn waits no longer for it. Lesson 49.
func TestAbortWaitsForFinishers(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(
		modeltest.Call("call_mail", "send_email", `{"to":"a@example.com"}`),
		modeltest.Call("call_look", "lookup", `{"q":"x"}`),
	))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var entered sync.WaitGroup
	entered.Add(2)
	never := make(chan struct{})
	defer close(never)
	cfg := engine.Config{
		Model: m, ModelName: "fake",
		Tools: []codexapi.Tool{
			{Type: "function", Name: "send_email", Parameters: json.RawMessage(`{"type":"object"}`)},
			{Type: "function", Name: "lookup", Parameters: json.RawMessage(`{"type":"object"}`)},
		},
		RunCall: func(ctx context.Context, call codexapi.Item) (string, bool) {
			entered.Done()
			if call.Name == "lookup" {
				<-never // does not listen to ctx
				return "too late", true
			}
			<-ctx.Done()
			return "cancelled before sending: nothing was sent", false
		},
		Parallel:         func(string) bool { return true },
		FinishesOnCancel: func(tool string) bool { return tool == "send_email" },
	}
	var done []engine.ToolDone
	cfg.Notify = func(ev engine.Event) {
		if d, ok := ev.(engine.ToolDone); ok {
			done = append(done, d)
		}
	}
	go func() { entered.Wait(); cancel() }() // both calls are in RunCall
	h := newHistory()
	if _, err := engine.RunTurn(ctx, cfg, h, "发邮件，再查一下"); !errors.Is(err, context.Canceled) {
		t.Fatalf("RunTurn = %v, want context.Canceled", err)
	}
	got := map[string]string{}
	for _, it := range h.ForPrompt() {
		if it.Type == "function_call_output" {
			got[it.CallID] = it.Output
		}
	}
	if got["call_mail"] != "cancelled before sending: nothing was sent" {
		t.Errorf("send_email's result = %q, want its own words", got["call_mail"])
	}
	if !strings.HasPrefix(got["call_look"], "aborted by user after ") {
		t.Errorf("lookup's result = %q, want the generic words", got["call_look"])
	}
	if len(done) != 2 || done[0].Call.CallID != "call_mail" || done[0].Aborted || done[0].Success == nil || *done[0].Success ||
		done[1].Call.CallID != "call_look" || !done[1].Aborted {
		var says []string
		for _, d := range done {
			says = append(says, fmt.Sprintf("%s aborted=%v %q", d.Call.Name, d.Aborted, d.Output))
		}
		t.Errorf("ToolDone: %s; want send_email's own result first, not aborted, failed; then lookup aborted", strings.Join(says, ", "))
	}
}
