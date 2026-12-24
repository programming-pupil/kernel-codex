package engine_test

import (
	"context"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestToolDoneSuccess: what RunCall says of a call reaches ToolDone, and
// the history gets the output alone, as through RunTool. Without RunCall,
// nobody says: Success is nil. Lesson 49.
func TestToolDoneSuccess(t *testing.T) {
	for _, viaRunCall := range []bool{true, false} {
		m := modeltest.New(t,
			modeltest.Calls(open("call_1", "A"), open("call_2", "Z")),
			modeltest.Answer("A 里有纸条，Z 不存在。"),
		)
		cfg, _ := newTurn(m)
		if viaRunCall {
			run := cfg.RunTool
			cfg.RunTool = nil // RunCall alone runs the calls
			cfg.RunCall = func(ctx context.Context, call codexapi.Item) (string, bool) {
				return run(ctx, call), call.CallID == "call_1"
			}
		}
		got := map[string]*bool{}
		cfg.Notify = func(ev engine.Event) {
			if d, ok := ev.(engine.ToolDone); ok {
				got[d.Call.CallID] = d.Success
			}
		}
		h := newHistory()
		if _, err := engine.RunTurn(context.Background(), cfg, h, "A 和 Z 里各有什么？"); err != nil {
			t.Fatal(err)
		}
		if len(got) != 2 {
			t.Fatalf("RunCall %v: ToolDone for %d calls, want 2", viaRunCall, len(got))
		}
		for id, want := range map[string]bool{"call_1": true, "call_2": false} {
			switch s := got[id]; {
			case !viaRunCall && s != nil:
				t.Errorf("RunTool: %s Success = %v, want nil: nobody said", id, *s)
			case viaRunCall && (s == nil || *s != want):
				t.Errorf("RunCall: %s Success = %v, want %v", id, s, want)
			}
		}
		// The second request carries the outputs, and nothing else of the calls'.
		second := m.Prompts()[1].Input
		for _, it := range second {
			if it.Type == "function_call_output" && it.Output == "" {
				t.Errorf("RunCall %v: %s went out without its output", viaRunCall, it.CallID)
			}
		}
	}
}
