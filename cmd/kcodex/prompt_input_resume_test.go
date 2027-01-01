//go:build unix

package main

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 83: kcodex debug prompt-input -resume.

// filesIn is what each file below dir has.
func filesIn(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		out[path] = string(b)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPromptInputResume: what a session is told as it goes on: the command it
// left running went with the kcodex it ran under, and the rules are others.
// It is what exec resume sends, item for item, and nothing is written.
func TestPromptInputResume(t *testing.T) {
	home := configHome(t, "include_environment_context = false\n", "")
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("c1", "exec_command", `{"cmd":"sleep 30","yield_time_ms":250}`)),
		modeltest.Answer("开发服务器起来了。"), modeltest.Answer("改好了。"))
	useModel(t, m)
	workDir(t)
	work, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("标题用中文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, _ := execRun(t, "-yolo", "-ask-wait", "0s", "把开发服务器起起来")
	if err := os.WriteFile(filepath.Join(work, "AGENTS.md"), []byte("标题用英文。\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	before := filesIn(t, home)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "prompt-input", "-blocks", "-yolo", "-resume", id, "把首页标题改成 Lin's Shop"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	got := regexp.MustCompile(` +[\d,]+ bytes(?: +~[\d,]+ tokens)?`).ReplaceAllString(stdout.String(), " N bytes")
	got = strings.ReplaceAll(got, work, "WORK")
	want := `gpt-6-luna: 11 items in the input, N bytes

00–07  the session so far N bytes

08  user       kcodex: agents_md N bytes
    | user: # AGENTS.md instructions for WORK
    | 
    | <INSTRUCTIONS>
    | These AGENTS.md instructions replace all previously provided AGENTS.md instructions.
    | … and 3 lines
    | N bytes  WORK/AGENTS.md

09  developer  kcodex: command_sessions N bytes
    | developer: <command_sessions>
    | Current command sessions for this thread (supersedes earlier snapshots). Exited sessions retain resu…
    | None.
    | </command_sessions>

10  user       you N bytes
    | user: 把首页标题改成 Lin's Shop

beside the input: reasoning.effort medium, reasoning.context all_turns, text.verbosity low, parallel_tool_calls false
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	items, _, _ := promptInput(t, "-yolo", "-resume", id, "把首页标题改成 Lin's Shop")
	after := filesIn(t, home)
	for path := range after {
		if after[path] != before[path] {
			t.Errorf("it wrote to %s", path)
		}
	}
	if len(after) != len(before) {
		t.Errorf("%d files in the kcodex home, there were %d", len(after), len(before))
	}

	execRun(t, "resume", "-yolo", id, "把首页标题改成 Lin's Shop")
	if got, want := asJSON(t, items), asJSON(t, inputOf(t, m.Prompts()[2])); got != want {
		t.Errorf("it shows\n%s\nexec resume sends\n%s", got, want)
	}
	stderr.Reset()
	if code := run([]string{"debug", "prompt-input", "-resume", "没有的", "你好"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "is no session id") {
		t.Errorf("a session there is not: exit code %d, %s", code, stderr.String())
	}
}

// TestPromptInputSwitched: the session goes on with other instructions, for it
// runs no commands now, not even what only looks: they are shown as those of a new session are, by their
// headings; or the user's own, and in which file those are. Lesson 84.
func TestPromptInputSwitched(t *testing.T) {
	home := configHome(t, "include_environment_context = false\n", "")
	useModel(t, modeltest.New(t, modeltest.Answer("好。")))
	workDir(t)
	id, _ := execRun(t, "-yolo", "-ask-wait", "0s", "在吗")
	blocks := func(args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "prompt-input", "-blocks", "-resume", id}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		return stdout.String()
	}
	if got := blocks("-yolo", "接着来"); strings.Contains(got, "kcodex: model_instructions") {
		t.Errorf("the same tools, and it is told\n%s", got)
	}
	got := blocks("-disable", "read_only_commands", "接着来")
	for _, want := range []string{"developer  kcodex: model_instructions ", "    | The following instructions replace the previous base instructions:\n", " bytes  # "} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("include_environment_context = false\ninstructions = \"你是保安。\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got = blocks("-yolo", "接着来")
	for _, want := range []string{"    | 你是保安。\n", "    | instructions, user "} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
}

// TestPromptInputTools: the session goes on without the tools that run commands
// and change files, or with one more: what the model is told of that, and by
// whom. It has the rest from the start of the session. Lesson 85.
func TestPromptInputTools(t *testing.T) {
	configHome(t, "include_environment_context = false\n", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-yolo", "-ask-wait", "0s", "在吗")
	const words = "接着来"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{nil, `
developer  kcodex: removed_tools N bytes
    | developer: <removed_tools>
    | The following tools are no longer available. Do not call them:
`},
		{[]string{"-yolo", "-c", "tools.update_plan.enabled=true"}, `
developer  kcodex: tools new or changed N bytes
    | additional_tools: functions [update_plan]
`},
	} {
		var stdout, stderr bytes.Buffer
		args := append(append([]string{"debug", "prompt-input", "-blocks", "-resume", id}, tt.args...), words)
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		got := regexp.MustCompile(` +[\d,]+ bytes(?: +~[\d,]+ tokens)?`).ReplaceAllString(stdout.String(), " N bytes")
		got = regexp.MustCompile(`(?m)^\d\d  `).ReplaceAllString(got, "")
		if !strings.Contains(got, tt.want) || strings.Contains(got, "kcodex: the tools") {
			t.Errorf("%q: it shows\n%s\nwant in it\n%s", tt.args, stdout.String(), tt.want)
		}
	}
}

// TestPromptInputExec: the same, for a model that has its tools in exec alone:
// which of those there are now, and which there are no more. Lesson 86.
func TestPromptInputExec(t *testing.T) {
	configHome(t, "include_environment_context = false\n[features]\ncode_mode = true\nincremental_exec_tools = true\n", "")
	m := modeltest.New(t, modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "-ask-wait", "0s", "在吗")
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "prompt-input", "-blocks", "-resume", id, "-c", "tools.update_plan.enabled=true", "-c", "features.view_image=false", "接着来"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	got := regexp.MustCompile(` +[\d,]+ bytes(?: +~[\d,]+ tokens)?`).ReplaceAllString(stdout.String(), " N bytes")
	for _, want := range []string{`
developer  kcodex: exec_tools N bytes
    | developer: <exec_tools>
    | tools.update_plan(args: { `, `
developer  kcodex: removed_exec_tools N bytes
    | developer: <removed_exec_tools>
    | The following tools are no longer available. Do not call them:
    | - tools.view_image
    | </removed_exec_tools>
`} {
		if !strings.Contains(regexp.MustCompile(`(?m)^\d\d  `).ReplaceAllString(got, ""), want) {
			t.Errorf("it shows\n%s\nwant in it\n%s", stdout.String(), want)
		}
	}
}
