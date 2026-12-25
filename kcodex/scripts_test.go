package kcodex_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 74: this test binary is a program that calls ServeScripts first
// thing. Its agents say so by Config.ScriptHost, one by one: the tests that
// make time pass want their scripts in this process.
func init() {
	if len(os.Args) == 2 && kcodex.ServeScripts(os.Args, os.Stdin, os.Stdout) {
		os.Exit(0)
	}
}

// deep breaks the engine: Go ends the process it is in.
const deep = `store("kept", 7); let o = {}; for (let i = 0; i < 6e4; i++) o = new Proxy(o, {}); o.x = 1; text("not here")`

// TestScriptsOutOfTheWay: one script ends its process, one cannot be
// stopped. The turn goes on, the model reads what became of them, a later
// script finds what was stored, and closing the session waits for nobody.
func TestScriptsOutOfTheWay(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(script("a", deep)),
		modeltest.Calls(script("b", `text(load("kept") + 1)`)),
		modeltest.Calls(script("c", "// @exec: {\"yield_time_ms\": 300}\n"+`text("at it"); /^(?=(a+)+$)/.test("a".repeat(60) + "b")`)),
		modeltest.Answer("好了。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{kcodex.CodeMode(), kcodex.CodeModeWait()}, ScriptHost: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	r, err := s.Run(t.Context(), "试试", nil)
	if err != nil || r.LastMessage != "好了。" {
		t.Fatalf("%+v, %v", r, err)
	}
	var said []string
	for _, it := range m.Prompts()[3].Input {
		if it.IsToolOutput() {
			said = append(said, it.Output)
		}
	}
	for i, want := range []string{"the process of the script died: stack overflow. No other script is affected, and what was stored is still there", "\n8", "\nat it"} {
		if !strings.Contains(said[i], want) {
			t.Errorf("the model read %q, want %q", said[i], want)
		}
	}
	start := time.Now()
	if err := s.Close(); err != nil {
		t.Error(err)
	}
	if took := time.Since(start); took > 900*time.Millisecond { // in this process it would be a second
		t.Errorf("closed after %v", took)
	}
}

// TestScriptHostWithoutWait: an agent that has CodeMode alone runs its scripts
// there too.
func TestScriptHostWithoutWait(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(script("a", deep)), modeltest.Answer("好了。"))
	a, err := kcodex.New(kcodex.Config{Model: m, ModelName: "fake", Tools: []kcodex.Tool{kcodex.CodeMode()}, ScriptHost: os.Args[0]})
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	if _, err := s.Run(t.Context(), "试试", nil); err != nil {
		t.Fatal(err)
	}
	if in := m.Prompts()[1].Input; !strings.Contains(in[len(in)-1].Output, "the process of the script died") {
		t.Errorf("the model read %q", in[len(in)-1].Output)
	}
	if err := s.Close(); err != nil {
		t.Error(err)
	}
}

// TestScriptHostChecked: an agent whose scripts could not run is not made;
// one that writes none does not look.
func TestScriptHostChecked(t *testing.T) {
	cfg := kcodex.Config{Model: modeltest.New(t), ModelName: "fake", Tools: []kcodex.Tool{kcodex.CodeMode()}}
	for path, want := range map[string]string{
		t.TempDir() + "/kcodex": "it cannot be started",
		"/bin/echo":             "that is no message",
	} {
		cfg.ScriptHost = path
		if _, err := kcodex.New(cfg); err == nil || !strings.HasPrefix(err.Error(), "kcodex: a process for scripts: ") || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	cfg.Tools = nil
	if _, err := kcodex.New(cfg); err != nil {
		t.Error(err)
	}
}
