package session

import (
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 68: time, and what ends a wait for it.

// TestCame: the channel is closed as long as something waits, whoever asks
// and however many; taking it starts the next wait.
func TestCame(t *testing.T) {
	p := newPendingInput()
	closed := func(ch <-chan struct{}) bool {
		select {
		case <-ch:
			return true
		default:
			return false
		}
	}
	first, second := p.came(), p.came()
	if closed(first) {
		t.Fatal("something came, before anything did")
	}
	p.put(codexapi.UserMessage("一"))
	p.put(codexapi.UserMessage("二"))
	if !closed(first) || !closed(second) || !closed(p.came()) {
		t.Error("something came, and not everyone who waits knows")
	}
	if len(p.arrived) != 1 {
		t.Error("the engine's own signal is gone")
	}
	if n := len(p.take()); n != 2 || closed(p.came()) {
		t.Errorf("took %d; what was taken still wakes the next to wait", n)
	}
	if p.take(); closed(p.came()) {
		t.Error("nothing taken, and something came")
	}
	p.put(codexapi.UserMessage("三"))
	if !closed(p.came()) {
		t.Error("the next one wakes nobody")
	}
}

// TestUserShellWakes: a command the user types while the model sleeps ends
// the sleep once it is over: what it wrote is for the next request, as a
// word of theirs is. Codex's does too (inject_if_running notifies).
func TestUserShellWakes(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(func() codexapi.Item {
		it := modeltest.Call("c1", "sleep", `{"duration_ms":3600000}`)
		it.Namespace = "clock"
		return it
	}()), modeltest.Answer("好。"))
	c := config(m)
	reg := tools.MustRegistry(tools.Sleep())
	c.Engine.Tools, c.Engine.RunCall = reg.Specs(), reg.RunCall
	s := Start(t.Context(), c)
	turn, err := s.StartTurn(t.Context(), "等部署")
	if err != nil {
		t.Fatal(err)
	}
	for asleep := false; !asleep; {
		te, ok := next(t, s).Msg.(TurnEvent)
		if ok {
			_, asleep = te.Event.(engine.ToolStarted)
		}
	}
	shellBeside(t, s, "echo 部署好了")
	if res := complete(t, s, turn.TurnID); res.Err != nil {
		t.Fatal(res.Err)
	}
	in := m.Prompts()[1].Input
	i := slices.IndexFunc(in, func(it codexapi.Item) bool { return it.Type == "function_call_output" })
	if i < 0 || i != len(in)-2 || !strings.HasSuffix(in[i].Output, "Sleep interrupted by new input.") ||
		!strings.Contains(in[i+1].Content[0].Text, "部署好了") {
		t.Errorf("the model read %+v", in)
	}
}
