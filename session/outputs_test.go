//go:build unix

package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/spill"
	"github.com/programming-pupil/kernel-codex/tools"
)

// saves is config, with outputs saved below the folder dir, for a model with a
// shell.
func saves(m *modeltest.Model, dir string) Config {
	c := config(m)
	c.Engine.Tools = []codexapi.Tool{tools.ExecCommand().Spec()}
	c.OutputsDir = dir
	return c
}

// lookAt is the file the text says all of it is in, "" if it says nothing.
func lookAt(text string) string {
	_, after, ok := strings.Cut(text, " bytes) is in ")
	if !ok {
		return ""
	}
	path, _, _ := strings.Cut(after, ": ")
	return path
}

// TestUserShellIsSaved: what a command the user runs writes is saved as one of
// the model's is, and the record says where; a short one leaves nothing.
func TestUserShellIsSaved(t *testing.T) {
	dir := filepath.Join(t.TempDir(), spill.SubDir)
	s := Start(t.Context(), saves(modeltest.New(t), dir))
	defer shutdown(s)
	next(t, s) // SessionConfigured
	run := func(command string) string {
		t.Helper()
		shell(t, s, command)
		for {
			if _, over := next(t, s).Msg.(TurnComplete); over {
				break
			}
		}
		return lastRecord(s)
	}
	if got := run("seq 1 30"); lookAt(got) != "" {
		t.Errorf("a short one: %s", got)
	}
	got := run("seq 1 30000; exit 3")
	path := lookAt(got)
	b, err := os.ReadFile(path)
	if err != nil || len(b) != 168_894 || !strings.HasSuffix(string(b), "\n29999\n30000\n") {
		t.Fatalf("%q: %v, %d bytes", path, err, len(b))
	}
	if !strings.HasSuffix(got, ": "+string(spill.ByShell)+".\n</result>\n</user_shell_command>") || !strings.Contains(got, "Exit code: 3") {
		t.Errorf("%s", got[len(got)-300:])
	}
	if !excerpt.Fits(got, excerpt.Gate(excerpt.InTokens(excerpt.Default))) {
		t.Errorf("%d tokens", excerpt.Tokens(got))
	}
	es, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(es) != 1 {
		t.Errorf("%v: %v on disk", err, es)
	}
}

// TestUserShellLeavesNothing: no file is left of a long one if the model keeps
// all of it, nor of one that was stopped.
func TestUserShellLeavesNothing(t *testing.T) {
	c := saves(modeltest.New(t), filepath.Join(t.TempDir(), spill.SubDir))
	c.Lookup = func(name string) models.Info {
		info := models.Fallback(name)
		info.TruncationPolicy = excerpt.InTokens(100_000)
		return info
	}
	s := Start(t.Context(), c)
	defer shutdown(s)
	next(t, s) // SessionConfigured
	files := func() []string {
		names, _ := filepath.Glob(filepath.Join(c.OutputsDir, "*", "*"))
		return names
	}
	ends := func() {
		t.Helper()
		for {
			switch next(t, s).Msg.(type) {
			case TurnComplete, TurnAborted:
				return
			}
		}
	}
	shell(t, s, "seq 1 15000")
	ends()
	if got := lastRecord(s); !strings.Contains(got, "\n7500\n") || lookAt(got) != "" || len(files()) != 0 {
		t.Errorf("kept whole: %v on disk, %d bytes", files(), len(got))
	}
	shell(t, s, "seq 1 30000; sleep 60")
	for start := time.Now(); len(files()) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Since(start) > 20*time.Second {
			t.Fatal("it is not saved as it comes")
		}
	}
	submitOp(t, s, Interrupt{})
	ends()
	if got := lastRecord(s); lookAt(got) != "" || len(files()) != 0 {
		t.Errorf("stopped: %v on disk: %s", files(), got)
	}
}

// TestNotWorthSaving: for a model that keeps next to nothing of an output, the
// path would be all it gets; what was saved before can be read all the same.
func TestNotWorthSaving(t *testing.T) {
	c := saves(modeltest.New(t), t.TempDir())
	s := &Session{outputs: spill.Open(c.OutputsDir, "s", nil, spill.Limits{})}
	for most, want := range map[int64]spill.Reader{60: "", 10_000: spill.ByShell} {
		c.Lookup = func(name string) models.Info {
			info := models.Fallback(name)
			info.TruncationPolicy = excerpt.InTokens(most)
			return info
		}
		if v := s.saving(&c); v.how != want || v.folder != s.outputs || (v.log() == nil) != (want == "") {
			t.Errorf("%d tokens: %+v", most, v)
		}
	}
	c.Engine.Tools = nil // nothing to read with
	if v := s.saving(&c); v.how != "" || v.log() != nil {
		t.Errorf("%+v", v)
	}
}

// TestGateSaves: what is too long is saved, and cut so that the gate has nothing
// left to do; what fits, or no result of a tool's, stays as it is, and so does
// everything in a session that saves nothing.
func TestGateSaves(t *testing.T) {
	long := strings.Repeat("订单 48213 ok\n", 3000)
	call := codexapi.Item{Type: "function_call", CallID: "c1", Name: "own"}
	script := codexapi.Item{Type: "custom_tool_call", CallID: "c2", Name: "exec"}
	limit := excerpt.InTokens(2000)
	in := []codexapi.Item{
		codexapi.UserMessage(long),
		codexapi.ToolOutput(call, "ok"),
		codexapi.ToolOutput(call, long),
		codexapi.ToolOutput(call, long+"\xff\xfe"),
		codexapi.ScriptNotice(script, 7, long),
	}
	folder := spill.Open(filepath.Join(t.TempDir(), spill.SubDir), "s", nil, spill.Limits{})
	out := saving{folder, spill.ByShell}.save(in, limit)
	for i, want := range []string{"", "", long, long + "\xff\xfe", in[4].Output} {
		path := lookAt(out[i].Output)
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Errorf("%d. %q has %d bytes, want %d", i, path, len(b), len(want))
		}
		if out[i].Cut.File != path && i != 4 {
			t.Errorf("%d. the client is told %+v", i, out[i].Cut)
		}
	}
	if cell, text, ok := out[4].Notice(); !ok || cell != 7 || !strings.HasPrefix(text, "订单 48213 ok\n") {
		t.Errorf("what a script says is not known as that any more: %.200q", out[4].Output)
	}
	again, cuts := throughGate(out, limit)
	for i := range again {
		if again[i].Output != out[i].Output {
			t.Errorf("%d. the gate cut it again", i)
		}
	}
	if len(cuts) != 2 || cuts[0].File == "" || cuts[1].File == "" {
		t.Errorf("%+v", cuts)
	}
	// However little the model keeps, there is room for the path.
	parts := codexapi.Item{Type: "function_call_output", CallID: "c3", OutputParts: []codexapi.ContentPart{codexapi.TextPart(long), codexapi.TextPart(long)}}
	for n := int64(100); n < 1500; n += n / 5 {
		for _, l := range []excerpt.Limit{excerpt.InTokens(n), {Mode: models.Bytes, Limit: n * 4}} {
			if !folder.Worth(l, spill.ByShell) {
				continue
			}
			out := saving{folder, spill.ByShell}.save(append(in, parts), l)
			again, _ := throughGate(out, l)
			for i := range again {
				if again[i].Output != out[i].Output || excerpt.Text(again[i].OutputParts) != excerpt.Text(out[i].OutputParts) {
					t.Errorf("%+v, %d. the gate cut it again", l, i)
				}
			}
		}
	}
	if got := (saving{}).save(in, limit); got[2].Output != long {
		t.Error("nothing is saved, and it is cut all the same")
	}
}
