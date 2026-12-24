package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecClock: who is given the tools of time: gpt-6 the time, and with a
// shell the sleep; the feature off, no sleep; an older model, neither. Lesson 68.
func TestExecClock(t *testing.T) {
	for _, tt := range []struct {
		flags []string
		want  []string // of the namespace clock
	}{
		{nil, []string{"clock.curr_time"}},
		{[]string{"-yolo"}, []string{"clock.curr_time", "clock.sleep"}},
		{[]string{"-yolo", "-disable", "sleep_tool"}, []string{"clock.curr_time"}},
		{[]string{"-yolo", "-m", "gpt-5.5"}, nil},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		workDir(t)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec"}, tt.flags...), "在吗"), &stdout, &stderr); code != 0 {
			t.Fatalf("%v: exit code = %d, stderr: %s", tt.flags, code, stderr.String())
		}
		var got []string
		for _, tool := range m.Prompts()[0].Tools {
			if tool.Name == "clock" {
				got = append(got, tool.QualifiedNames()...)
			}
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("%v: the model gets %q, want %q", tt.flags, got, tt.want)
		}
	}
}

// TestExecSleeps: the user sees for how long, in words for people; the
// model reads what its tool says.
func TestExecSleeps(t *testing.T) {
	call := modeltest.Call("c1", "sleep", `{"duration_ms":2}`)
	call.Namespace = "clock"
	m := modeltest.New(t, modeltest.Calls(call), modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "等一下"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if got := stderr.String(); !strings.Contains(got, "\nsleeping: up to 2ms\n succeeded in ") || !strings.Contains(got, "Sleep completed.\n") {
		t.Errorf("stderr:\n%s", got)
	}
	for args, want := range map[string]string{`{"duration_ms":5400000}`: "1h30m0s", `{"duration_ms":"long"}`: "0s", `{`: "0s"} {
		if got := asleep(codexapi.Item{Type: "function_call", Namespace: "clock", Name: "sleep", Arguments: args}).String(); got != want {
			t.Errorf("%s: %s, want %s", args, got, want)
		}
	}
}

// TestExecTimeReminder: the feature is off; on, the first request ends with
// the time, and the user is warned that it is not done.
func TestExecTimeReminder(t *testing.T) {
	for _, on := range []bool{false, true} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		workDir(t)
		args := []string{"exec", "在吗"}
		if on {
			args = []string{"exec", "-enable", "current_time_reminder", "在吗"}
		}
		var stdout, stderr bytes.Buffer
		if code := run(args, &stdout, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		in := m.Prompts()[0].Input
		last := in[len(in)-1].Content[0].Text
		if got := strings.HasPrefix(last, "<current_time_reminder>It is "); got != on {
			t.Errorf("on %t: the first request ends with %q", on, last)
		}
		if got := strings.Contains(stderr.String(), "under-development features enabled: current_time_reminder"); got != on {
			t.Errorf("on %t: stderr:\n%s", on, stderr.String())
		}
	}
}
