package session

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 56: a custom_tool_call left without its result is answered as a
// function_call is, in its own kind, wherever the session does it.

// TestInterruptRepairsCustomCall: as TestInterruptRepairsCalls, for a
// custom call; one that has its result gets no second one.
func TestInterruptRepairsCustomCall(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("好的。"))
	s := Start(t.Context(), config(m))
	st := newStubborn(t)
	done := modeltest.CustomCall("call_0", "note", "a")
	st.first = []codexapi.Item{done, codexapi.ToolOutput(done, "noted"), modeltest.CustomCall("call_1", "note", "b")}
	if _, err := s.start(t.Context(), st, ""); err != nil {
		t.Fatal(err)
	}
	<-st.running
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	items := s.history.ForPrompt()
	if len(items) != 6 || items[3].Type != "custom_tool_call" || items[4].Type != "custom_tool_call_output" ||
		items[4].CallID != "call_1" || items[4].Output != "aborted" {
		t.Errorf("history = %q, want the call answered \"aborted\"", describeItems(items))
	}
	if _, done := runTurn(t, s, "接着说"); done.Err != nil {
		t.Errorf("the next turn: %v", done.Err)
	}
}

// TestRestoreCustomCalls: a session file with two custom calls, the
// second left unanswered by a process that died: both come back whole,
// text and all, the second answered "aborted".
func TestRestoreCustomCalls(t *testing.T) {
	const text = "第一行 \"a\"\n第二行 <b>\n"
	m := modeltest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "note", text)),
		modeltest.Calls(modeltest.CustomCall("call_2", "note", text)), modeltest.Answer("记下了。"))
	cfg := config(m)
	running, release := make(chan struct{}), make(chan struct{})
	cfg.Engine.RunTool = func(_ context.Context, call codexapi.Item) string {
		if call.CallID == "call_2" {
			close(running)
			<-release
		}
		return "noted"
	}
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	start, err := s.StartTurn(t.Context(), "记两笔")
	if err != nil {
		t.Fatal(err)
	}
	within(t, "the second call to start", func() any { <-running; return nil })
	b, err := os.ReadFile(cfg.Rollout.Path()) // what a kill -9 now would leave
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), filepath.Base(cfg.Rollout.Path()))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	close(release)
	complete(t, s, start.TurnID)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}

	m2 := modeltest.New(t, modeltest.Answer("好。"))
	s2, r := resume(t, path, config(m2))
	if got := r.Aborted(); !slices.Equal(got, []string{"call_2"}) {
		t.Errorf("Aborted() = %q, want call_2", got)
	}
	if _, done := runTurn(t, s2, "接着来"); done.Err != nil {
		t.Fatalf("turn after the resume: %v", done.Err)
	}
	if err := s2.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	in := m2.Prompts()[0].Input
	var kinds []string
	for _, it := range in {
		kinds = append(kinds, it.Type)
	}
	if got, want := strings.Join(kinds, " "), "message message custom_tool_call custom_tool_call_output "+
		"custom_tool_call custom_tool_call_output message"; got != want {
		t.Fatalf("request after the resume: %s\nwant: %s", got, want)
	}
	if in[2].Input != text || in[3].Output != "noted" || in[4].Input != text || in[5].Output != "aborted" {
		t.Errorf("request after the resume: %+v", in[2:6])
	}
}

// TestFreeformOwnTools: giving a turn's model the custom form of the tools
// leaves the session's own list, the one the next turn's model is given
// its form from, as it was, down to the tools in a namespace.
func TestFreeformOwnTools(t *testing.T) {
	custom := codexapi.CustomTool("note", "d", nil)
	fn := codexapi.Tool{Type: "function", Name: "note", Freeform: &custom}
	cfg := catalogConfig(modeltest.New(t))
	cfg.Engine.Tools = []codexapi.Tool{fn, codexapi.NamespaceTool("ns", "", fn), {Type: "function", Name: "look"}}
	kinds := func(ts []codexapi.Tool) string {
		return ts[0].Type + " " + ts[1].Tools[0].Type + " " + ts[2].Type
	}
	info := cfg.Lookup("gpt-6.2-sol")
	if got := kinds(cfg.forRequests(info).Tools); got != "custom custom function" {
		t.Errorf("a model that takes patches freeform gets %s", got)
	}
	info.ApplyPatchToolType = ""
	if got := kinds(cfg.forRequests(info).Tools); got != "function function function" {
		t.Errorf("the next model, which does not, gets %s", got)
	}
}
