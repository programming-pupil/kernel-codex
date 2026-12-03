package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// typo is a config.toml with a key misspelled: model_reasoning_effort.
const typo = "model = \"gpt-6.2-sol\"\nmodel_reasoning_efort = \"high\"\n"

// TestExecUnknownKey: a key kcodex does not read is let through, with a
// warning that says which layer sets it; the run goes on, without it.
func TestExecUnknownKey(t *testing.T) {
	home := configHome(t, typo, "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	code, _, stderr := execIn(t)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr)
	}
	real, _ := filepath.EvalSymlinks(home)
	want := "kcodex: warning: kcodex is ignoring 1 unrecognized configuration setting. Check for typos or deprecated settings.\n" +
		"  user " + filepath.Join(real, "config.toml") + ": `model_reasoning_efort` is ignored.\n"
	if !strings.Contains(stderr, want) {
		t.Errorf("stderr is missing\n%s\nin\n%s", want, stderr)
	}
	// The default is the model's (Lesson 24): gpt-6.2-sol's is low.
	if p := m.Prompts()[0]; p.Reasoning == nil || p.Reasoning.Effort != "low" {
		t.Errorf("reasoning %+v: want the model's default, low", p.Reasoning)
	}
}

// TestExecStrictConfig: with -strict-config, the same key stops exec
// before any request, and the error says where it is.
func TestExecStrictConfig(t *testing.T) {
	home := configHome(t, typo, "")
	m := modeltest.New(t)
	useModel(t, m)
	workDir(t)
	code, _, stderr := execIn(t, "-strict-config")
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	real, _ := filepath.EvalSymlinks(home)
	want := "kcodex: " + filepath.Join(real, "config.toml") + ":2:1: unknown configuration field `model_reasoning_efort`\n"
	if stderr != want {
		t.Errorf("stderr =\n%s\nwant\n%s", stderr, want)
	}
	if n := len(m.Prompts()); n != 0 {
		t.Errorf("%d requests, want none", n)
	}
}

// TestDebugConfigUnknown: debug config shows the key as any other, next
// to the one it was meant to be, and warns about it on stderr; with
// -strict-config, it fails.
func TestDebugConfigUnknown(t *testing.T) {
	configHome(t, typo, "")
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "config"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `  model_reasoning_efort = "high"   # 3 user`) {
		t.Errorf("stdout:\n%s", stdout.String())
	}
	if !strings.Contains(stderr.String(), "`model_reasoning_efort` is ignored.") {
		t.Errorf("stderr:\n%s", stderr.String())
	}
	stdout.Reset()
	stderr.Reset()
	if code := run([]string{"debug", "config", "-strict-config"}, &stdout, &stderr); code != 1 {
		t.Errorf("-strict-config: exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr.String(), "config.toml:2:1: unknown configuration field `model_reasoning_efort`") {
		t.Errorf("-strict-config: stderr:\n%s", stderr.String())
	}
}

// TestExecProcessModeBad: a process_mode that is not one of the two stops
// exec, and says which file set it.
func TestExecProcessModeBad(t *testing.T) {
	configHome(t, "[responses]\nprocess_mode = \"stream\"\n", "")
	m := modeltest.New(t)
	useModel(t, m)
	workDir(t)
	code, _, stderr := execIn(t)
	if want := `kcodex: config: responses.process_mode = "stream" (user `; code != 1 || !strings.Contains(stderr, want) {
		t.Errorf("exit code = %d, stderr: %s\nwant %s…", code, stderr, want)
	}
}
