package main

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// useTerminal makes kcodex take every stream for a terminal, or none, for
// the rest of the test.
func useTerminal(t *testing.T, terminal bool) {
	t.Helper()
	saved := isTerminal
	isTerminal = func(any) bool { return terminal }
	t.Cleanup(func() { isTerminal = saved })
}

// TestExecAnswerOnStdout: the steps go to stderr, the answer to stdout,
// alone, so `kcodex exec … > answer.md` gets the answer and nothing else.
func TestExecAnswerOnStdout(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看看 go.mod。"),
			modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("要求 Go 1.25。"),
	)
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "要求哪个 Go 版本？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if got, want := stdout.String(), "要求 Go 1.25。\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
	for _, s := range []string{"model: gpt-6-luna", "tools: read_file, list_dir", "user\n要求哪个 Go 版本？\n",
		"kcodex\n我先看看 go.mod。\n", "kcodex\n要求 Go 1.25。\n"} {
		if !strings.Contains(stderr.String(), s) {
			t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
		}
	}
	if n := len(m.Prompts()); n != 2 {
		t.Errorf("sent %d requests, want 2", n)
	}
}

// TestExecOneTerminal: with stdout and stderr on the same terminal, the
// answer is already there, among the steps; it is not printed twice.
func TestExecOneTerminal(t *testing.T) {
	useModel(t, modeltest.New(t, modeltest.Answer("会。")))
	useTerminal(t, true)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "会吗？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if stdout.Len() != 0 {
		t.Errorf("stdout = %q, want nothing", stdout.String())
	}
	if n := strings.Count(stderr.String(), "会。"); n != 1 {
		t.Errorf("the answer shows %d times, want once:\n%s", n, stderr.String())
	}
}

// TestExecExitCodes: 0 with an answer, 1 when the turn fails or is
// interrupted, 2 when the command line is wrong. Nothing on stdout but
// an answer.
func TestExecExitCodes(t *testing.T) {
	limited := &codexapi.APIError{StatusCode: 429, Type: "requests",
		Code: "rate_limit_exceeded", Message: "Rate limit reached for requests."}
	tests := []struct {
		name   string
		args   []string
		script []modeltest.Reply
		code   int
		want   string // in stderr
	}{
		{"answer", []string{"会吗？"}, []modeltest.Reply{modeltest.Answer("会。")}, 0, "kcodex\n会。"},
		{"rate limited", []string{"会吗？"}, []modeltest.Reply{modeltest.Fail(limited)}, 1,
			"ERROR: request 1: HTTP 429 rate_limit_exceeded: Rate limit reached for requests."},
		{"interrupted", []string{"会吗？"}, []modeltest.Reply{modeltest.Fail(context.Canceled)}, 1, "turn interrupted"},
		{"no prompt", nil, nil, 2, "Usage: kcodex exec"},
		{"bad flag", []string{"-x", "会吗？"}, nil, 2, "flag provided but not defined: -x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			useModel(t, modeltest.New(t, tt.script...))
			workDir(t)
			var stdout, stderr bytes.Buffer
			code := run(append([]string{"exec"}, tt.args...), &stdout, &stderr)
			if code != tt.code {
				t.Errorf("exit code = %d, want %d; stderr: %s", code, tt.code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("stderr is missing %q:\n%s", tt.want, stderr.String())
			}
			if tt.code != 0 && stdout.Len() != 0 {
				t.Errorf("stdout = %q, want nothing", stdout.String())
			}
		})
	}
}

// TestExecDevNullIsNotATerminal: in a terminal, kcodex exec "…" 2>/dev/null
// hides the steps. If /dev/null passed for a terminal, kcodex would take
// stdout and stderr for the same screen and keep the answer off stdout:
// nothing would show at all.
func TestExecDevNullIsNotATerminal(t *testing.T) {
	f, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Errorf("isTerminal(%s) = true, want false", os.DevNull)
	}
}

// TestExecShellOnlyWithTheFlag: exec_command and write_stdin are the
// model's only with -dangerously-bypass-approvals-and-sandbox, or -yolo:
// kcodex has no sandbox and asks no approval yet. Without it, a call to
// one is to a tool the model does not have. Lesson 50. Without the commands
// that only look (Lesson 111), that is.
func TestExecShellOnlyWithTheFlag(t *testing.T) {
	for _, flag := range []string{"", "-yolo", "-dangerously-bypass-approvals-and-sandbox"} {
		m := modeltest.New(t,
			modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo hi; exit 4"}`)),
			modeltest.Answer("跑完了。"))
		useModel(t, m)
		workDir(t)
		args := []string{"exec", "-disable", "read_only_commands", "跑一下"}
		if flag != "" {
			args = []string{"exec", flag, "跑一下"}
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit code = %d, stderr: %s", flag, code, stderr.String())
		}
		tools, out := "tools: read_file, list_dir, clock.curr_time, view_image\n", "error: unknown tool exec_command"
		if flag != "" {
			tools, out = "tools: read_file, list_dir, exec_command, write_stdin, apply_patch, clock.curr_time, clock.sleep, view_image\n", "Process exited with code 4\nOriginal token count: 2\nOutput:\nhi\n"
		}
		if !strings.Contains(stderr.String(), tools) {
			t.Errorf("%q: stderr is missing %q:\n%s", flag, tools, stderr.String())
		}
		var sent string
		for _, it := range m.Prompts()[1].Input {
			if it.Type == "function_call_output" {
				sent = it.Output
			}
		}
		if !strings.Contains(sent, out) {
			t.Errorf("%q: the call's answer %q, want it to say %q", flag, sent, out)
		}
	}
}
