package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestDebugTurn: the CI file says the Go version comes from go.mod, so the
// model reads one, then the other, then answers: three requests in one
// turn. The output numbers the items as the history does.
func TestDebugTurn(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看 CI 配置。"),
			modeltest.Call("call_1", "read_file", `{"path":".github/workflows/ci.yml"}`)),
		modeltest.Calls(modeltest.Call("call_2", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("CI 用 1.25.x，和 go.mod 一致。"),
	)
	useModel(t, m)
	workDir(t)

	var stdout, stderr bytes.Buffer
	code := run([]string{"debug", "turn", "CI 用的 Go 版本和 go.mod 一致吗？"}, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if n := len(m.Prompts()); n != 3 {
		t.Fatalf("sent %d requests, want 3", n)
	}
	want := []string{
		"→ request 1: [0]–[1]",
		"← reply 1: [2]–[3] → 1 tool call: run it, then send request 2",
		`    [4] run read_file {"path":".github/workflows/ci.yml"} → 19 bytes`,
		"→ request 2: [0]–[4], the history so far",
		"← reply 2: [5] → 1 tool call: run it, then send request 3",
		`    [6] run read_file {"path":"go.mod"} → 24 bytes`,
		"→ request 3: [0]–[6], the history so far",
		"← reply 3: [7] → no tool call: the turn is over",
		"answer: CI 用 1.25.x，和 go.mod 一致。",
	}
	out := stdout.String()
	last := -1
	for _, s := range want {
		i := strings.Index(out, s)
		if i < 0 {
			t.Fatalf("output is missing %q:\n%s", s, out)
		}
		if i < last {
			t.Fatalf("%q is out of order:\n%s", s, out)
		}
		last = i
	}
}
