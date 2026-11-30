package engine_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestRunTurnToolStarted: each call is announced right before it runs and
// reported right after, one call at a time, in the order the model made
// them, so a caller can show what is running now and how long it took.
func TestRunTurnToolStarted(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(open("call_1", "A"), open("call_2", "B")),
		modeltest.Answer("A 里有纸条，B 是空的。"),
	)
	cfg, _ := newTurn(m)
	var got []string
	run := cfg.RunTool
	cfg.RunTool = func(ctx context.Context, call codexapi.Item) string {
		got = append(got, "run "+call.CallID)
		return run(ctx, call)
	}
	cfg.Notify = func(ev engine.Event) {
		switch ev := ev.(type) {
		case engine.RequestSent:
			got = append(got, fmt.Sprintf("request %d", ev.N))
		case engine.ReplyReceived:
			got = append(got, fmt.Sprintf("reply %d", ev.N))
		case engine.ToolStarted:
			got = append(got, "started "+ev.Call.CallID)
		case engine.ToolDone:
			got = append(got, "done "+ev.Call.CallID)
		}
	}
	if _, err := engine.RunTurn(context.Background(), cfg, newHistory(), "A 和 B 里各有什么？"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"request 1", "reply 1",
		"started call_1", "run call_1", "done call_1",
		"started call_2", "run call_2", "done call_2",
		"request 2", "reply 2",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("events:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
