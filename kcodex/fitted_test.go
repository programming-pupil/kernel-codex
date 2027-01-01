package kcodex_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/spill"
)

// Lesson 106: with little room left, the model gets less of an output.

// prints is a command that writes 1,500 lines, of some 20 tokens each.
const prints = `{"cmd":"i=0; while [ $i -lt 1500 ]; do i=$((i+1)); echo \"$i: 7 boxes of tea on shelf 2, 9 in the book, look again\"; done"}`

// inTightRoom is an agent whose first reply leaves about 6,000 tokens. The next one has calls in
// it, and out is what the model has of the last one's output then.
func inTightRoom(t *testing.T, calls []codexapi.Item, change func(*kcodex.Config)) (out string, cuts []kcodex.OutputCut) {
	t.Helper()
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c0", "exec_command", `{"cmd":"echo ok"}`)).Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: 11_900, OutputTokens: 100, TotalTokens: 12_000}
	}), modeltest.Calls(calls...), modeltest.Answer("看完了。"))
	home := t.TempDir()
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", BypassApprovals: true, Cwd: home, OutputsDir: filepath.Join(home, "outputs"), Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.CodeMode()},
		ToolMode: kcodex.ToolModeCodeMode}
	cfg.ModelOverrides.ContextWindow = 20_000
	cfg.Features = map[string]bool{"fitted_outputs": true}
	if change != nil {
		change(&cfg)
	}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	if _, err := a.Start(t.Context()).Run(t.Context(), "看一遍", func(ev kcodex.Event) {
		if c, ok := ev.(kcodex.OutputCut); ok {
			cuts = append(cuts, c)
		}
	}); err != nil {
		t.Fatal(err)
	}
	in := m.Prompts()[2].Input
	return in[len(in)-1].Result().String(), cuts
}

// TestFittedCommand: exec_command cuts what it returns itself, and is told how much there is
// room for. So it is cut once, and says where all of it is.
func TestFittedCommand(t *testing.T) {
	out, cuts := inTightRoom(t, []codexapi.Item{modeltest.Call("c1", "exec_command", prints)}, nil)
	if n := excerpt.Tokens(out); n > 3_300 || n < 2_500 || strings.Count(out, "tokens truncated") != 1 || strings.Count(out, excerpt.Warns) != 1 {
		t.Errorf("%d tokens, cut %d times: …%s", n, strings.Count(out, "tokens truncated"), out[max(len(out)-300, 0):])
	}
	notes := spill.Notes(out)
	if len(notes) != 1 || notes[0].Lines != 1_500 {
		t.Fatalf("it says of the file: %+v", notes)
	}
	if b, err := os.ReadFile(notes[0].Path); err != nil || !strings.Contains(string(b), "\n1500: ") {
		t.Errorf("the file has %d bytes, %v", len(b), err)
	}
	if len(cuts) != 1 || !cuts[0].ToFit {
		t.Errorf("the program hears %+v", cuts)
	}

	// Unless it is turned on, room or not, the output is cut where it always is.
	home := t.TempDir()
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", prints)).Completing(func(c *codexapi.Completed) {
		c.Usage = &codexapi.Usage{InputTokens: 11_900, OutputTokens: 100, TotalTokens: 12_000}
	}), modeltest.Answer("看完了。"))
	cfg := kcodex.Config{Model: m, ModelName: "gpt-6-luna", BypassApprovals: true, Cwd: home, OutputsDir: filepath.Join(home, "outputs"), Tools: []kcodex.Tool{kcodex.ExecCommand()}}
	cfg.ModelOverrides.ContextWindow, cfg.Features = 20_000, map[string]bool{"auto_compaction": false} // over the line, and no summary
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	closedAtEnd(t, a)
	cuts = nil
	_, err = a.Start(t.Context()).Run(t.Context(), "看一遍", func(ev kcodex.Event) {
		if c, ok := ev.(kcodex.OutputCut); ok {
			cuts = append(cuts, c)
		}
	})
	if err != nil || len(cuts) != 1 || cuts[0].ToFit || cuts[0].Read < 9_000 {
		t.Errorf("not turned on: %+v, %v", cuts, err)
	}
}

// TestFittedNotForAScript: what a script calls goes to the script, and takes no room.
func TestFittedNotForAScript(t *testing.T) {
	code := `const r = await tools.exec_command(` + prints + `); text("it has " + r.output.length);`
	out, cuts := inTightRoom(t, []codexapi.Item{modeltest.CustomCall("c1", "exec", code)}, nil)
	if len(cuts) != 0 || !strings.Contains(out, "it has ") {
		t.Errorf("%+v, %q", cuts, out)
	}
	usual, _ := inTightRoom(t, []codexapi.Item{modeltest.CustomCall("c1", "exec", code)}, func(c *kcodex.Config) { c.Features = map[string]bool{"fitted_outputs": false} })
	if got, want := out[strings.Index(out, "it has "):], usual[strings.Index(usual, "it has "):]; got != want {
		t.Errorf("%q, and with fitted_outputs off %q", got, want)
	}

	// Nor does it leave less for the call that comes after the script.
	after := modeltest.Call("c2", "exec_command", prints)
	_, quiet := inTightRoom(t, []codexapi.Item{modeltest.CustomCall("c1", "exec", `text("nothing")`), after}, nil)
	_, busy := inTightRoom(t, []codexapi.Item{modeltest.CustomCall("c1", "exec", `await tools.exec_command({cmd: "echo 1"}); await tools.exec_command({cmd: "echo 2"}); text("nothing")`), after}, nil)
	if len(quiet) != 1 || len(busy) != 1 || busy[0].Read < quiet[0].Read-50 {
		t.Errorf("after a script that calls two tools %+v, after one that calls none %+v", busy, quiet)
	}
}
