package main

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecUpdatePlan: the model gets update_plan if the config says so and
// not else; its plan is shown as a list each time, not as the JSON it came
// in, and a call that is refused is shown as any other. Lesson 58.
func TestExecUpdatePlan(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "update_plan",
			`{"plan":[{"step":"找到用法","status":"in_progress"},{"step":"改名","status":"pending"}]}`)),
		modeltest.Calls(modeltest.Call("call_2", "update_plan",
			`{"plan":[{"step":"找到用法","status":"in_progress"},{"step":"改名","status":"in_progress"}]}`)),
		modeltest.Calls(modeltest.Call("call_3", "update_plan",
			`{"explanation":"只有两处","plan":[{"step":"找到用法","status":"completed"},{"step":"改名","status":"in_progress"}]}`)),
		modeltest.Answer("改好了。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-c", "tools.update_plan.enabled=true", "改名"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	_, got, _ := strings.Cut(stderr.String(), "改名\n") // after the prompt
	got = regexp.MustCompile(` in \d+ms:`).ReplaceAllString(got, " in Nms:")
	want := `plan
  → 找到用法
  • 改名
tool
update_plan {"plan":[{"step":"找到用法","status":"in_progress"},{"step":"改名","status":"in_progress"}]}
 failed in Nms:
error: at most one step can be in_progress at a time, these are: "找到用法", "改名". The plan is as it was
plan
只有两处
  ✓ 找到用法
  → 改名
`
	if !strings.HasPrefix(got, want) {
		t.Errorf("got:\n%s\nwant it to start with:\n%s", got, want)
	}

	for _, tt := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"-c", "tools.update_plan.enabled=false"}, false},
		{[]string{"-c", "tools.update_plan.enabled=true"}, true},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		if code := run(append(append([]string{"exec"}, tt.args...), "你好"), &stdout, &stderr); code != 0 {
			t.Fatalf("%v: exit code = %d, stderr: %s", tt.args, code, stderr.String())
		}
		var names []string
		for _, tool := range m.Prompts()[0].Tools {
			names = append(names, tool.Name)
		}
		if got := slices.Contains(names, "update_plan"); got != tt.want {
			t.Errorf("%v: the model gets %v", tt.args, names)
		}
	}
}
