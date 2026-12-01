package engine_test

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRunTurnStopsMidTool: the model calls three tools; the second does
// not heed ctx, and the turn is stopped while it runs. RunTurn does not
// wait for it: it returns at once, and every call has its result, the
// second "aborted by user after …", the third, which never ran, "aborted
// before dispatch". The history is still good to send.
func TestRunTurnStopsMidTool(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(open("call_1", "A"), open("call_2", "C"), open("call_3", "B")))
	cfg, _ := newTurn(m)
	started := make(chan struct{}) // call_2 is running
	stuck := make(chan struct{})   // call_2 waits for this, whatever ctx says
	t.Cleanup(func() { close(stuck) })
	var mu sync.Mutex
	var ran, events []string
	cfg.RunTool = func(_ context.Context, call codexapi.Item) string {
		mu.Lock()
		ran = append(ran, call.CallID)
		mu.Unlock()
		if call.CallID == "call_2" {
			close(started)
			<-stuck
		}
		return "found " + call.CallID
	}
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.ToolStarted:
			events = append(events, "started "+ev.Call.CallID)
		case engine.ToolDone:
			if ev.Aborted {
				events = append(events, "aborted "+ev.Call.CallID)
			} else {
				events = append(events, "done "+ev.Call.CallID)
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h := newHistory()
	type result struct {
		res engine.Result
		err error
	}
	got := make(chan result, 1)
	go func() {
		res, err := engine.RunTurn(ctx, cfg, h, "三个盒子里各有什么？")
		got <- result{res, err}
	}()
	<-started
	cancel()
	var r result
	select {
	case r = <-got:
	case <-time.After(time.Second):
		t.Fatal("RunTurn: still waiting for the tool a second after the turn was stopped")
	}
	if !errors.Is(r.err, context.Canceled) || r.res.Requests != 1 {
		t.Errorf("RunTurn = %+v, %v; want 1 request, context.Canceled", r.res, r.err)
	}
	items := h.ForPrompt()
	if err := modeltest.PairingError(items); err != nil {
		t.Fatal(err)
	}
	outputs := map[string]string{}
	for _, it := range items {
		if it.Type == "function_call_output" {
			outputs[it.CallID] = it.Output
		}
	}
	if outputs["call_1"] != "found call_1" {
		t.Errorf("call_1's result = %q, want found call_1", outputs["call_1"])
	}
	if !regexp.MustCompile(`^aborted by user after [0-9]+\.[0-9]s$`).MatchString(outputs["call_2"]) {
		t.Errorf("call_2's result = %q, want aborted by user after N.Ns", outputs["call_2"])
	}
	if outputs["call_3"] != "aborted before dispatch" {
		t.Errorf("call_3's result = %q, want aborted before dispatch", outputs["call_3"])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(ran) != 2 {
		t.Errorf("tools run: %q, want call_1 and call_2 only", ran)
	}
	want := []string{"started call_1", "done call_1", "started call_2", "aborted call_2"}
	if len(events) != len(want) {
		t.Fatalf("events %q, want %q", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("event %d = %q, want %q", i, events[i], want[i])
		}
	}
}

// TestRunTurnStoppedBeforeRequest: a turn stopped before its first
// request records the user's message, and sends nothing.
func TestRunTurnStoppedBeforeRequest(t *testing.T) {
	cfg, _ := newTurn(modeltest.New(t)) // asked anything, it fails the test
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := newHistory()
	res, err := engine.RunTurn(ctx, cfg, h, "还在吗？")
	if !errors.Is(err, context.Canceled) || res.Requests != 0 {
		t.Errorf("RunTurn = %+v, %v; want no request, context.Canceled", res, err)
	}
	if items := h.ForPrompt(); len(items) != 2 || items[1].Content[0].Text != "还在吗？" {
		t.Errorf("history = %+v, want the instructions and the user's message", items)
	}
}
