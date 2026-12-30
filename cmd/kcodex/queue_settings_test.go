package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 23: debug queue changes settings between turns, and while one
// runs.

// asked is the model and the effort of each request m got.
func asked(m *modeltest.Model) []string {
	var got []string
	for _, p := range m.Prompts() {
		effort := ""
		if p.Reasoning != nil {
			effort = p.Reasoning.Effort
		}
		got = append(got, p.Model+"/"+effort)
	}
	return got
}

// TestDebugQueueSettings: two changes in a row go in one UpdateSettings,
// between the turns; the next turn asks for what it set. With -allow, a
// model not in the list is refused, and changes nothing: the third turn
// asks for what the second did.
func TestDebugQueueSettings(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	args := []string{"debug", "queue", "-allow", "gpt-6-luna,gpt-5.5",
		"第一问", "/model gpt-5.5", "/effort low", "第二问", "/model gpt-x", "第三问"}
	if code := run(args, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → StartTurn "第一问"
  0.000s ← reply: started turn 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" RequestSent: request 1, 2 items, asks for gpt-6-luna medium
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="1" TurnComplete: 1 request, last message "一。"
  0.000s → UpdateSettings model=gpt-5.5 effort=low
  0.000s ← reply: in force
  0.000s ← id="2" SettingsApplied: gpt-5.5 low, approval on-request, cwd (the process's)
  0.000s → StartTurn "第二问"
  0.000s ← reply: started turn 3
  0.000s ← id="3" TurnStarted
  0.000s ← id="3" RequestSent: request 1, 4 items, asks for gpt-5.5 low
  0.000s ← id="3" Spent: not said (not reported)
  0.000s ← id="3" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="3" TurnComplete: 1 request, last message "二。"
  0.000s → UpdateSettings model=gpt-x
  0.000s ← reply: invalid settings: model "gpt-x" is not allowed (-allow gpt-6-luna,gpt-5.5)
  0.000s → StartTurn "第三问"
  0.000s ← reply: started turn 5
  0.000s ← id="5" TurnStarted
  0.000s ← id="5" RequestSent: request 1, 6 items, asks for gpt-5.5 low
  0.000s ← id="5" Spent: not said (not reported)
  0.000s ← id="5" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="5" TurnComplete: 1 request, last message "三。"
  0.000s → Shutdown, id 6
  0.000s ← id="6" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

// TestDebugQueueSettingsSteer: -x steer -with: the prompt steered into the
// running turn brings a change. The turn's next request carries the
// prompt, and still asks for the model the turn started with; the change
// is in force for the turns after it (SettingsApplied, with the steered
// input's id).
func TestDebugQueueSettingsSteer(t *testing.T) {
	stdout := &watchWriter{want: "steered into turn 1", seen: make(chan struct{})}
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "list_dir", `{"path":"."}`)),
		modeltest.Answer("只有 go.mod。"),
	)
	useModel(t, &held{Model: m, until: stdout.seen})
	stillClock(t)
	workDir(t)
	var stderr bytes.Buffer
	args := []string{"debug", "queue", "-x", "steer", "-with", "列出当前目录里的文件。", "/model gpt-5.5", "只要 go 开头的。"}
	if code := run(args, stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	got := stdout.String()
	for _, line := range []string{
		`→ StartOrSteerWith "只要 go 开头的。", model=gpt-5.5`,
		`← reply: steered into turn 1`,
		`← id="2" SettingsApplied: gpt-5.5 medium, approval on-request`,
		`← id="1" RequestSent: request 2, 5 items, asks for gpt-6-luna medium`,
	} {
		if !strings.Contains(got, line) {
			t.Errorf("no line %q in:\n%s", line, got)
		}
	}
	if got, want := asked(m), []string{"gpt-6-luna/medium", "gpt-6-luna/medium"}; !slices.Equal(got, want) {
		t.Errorf("asked for %q, want %q", got, want)
	}
}

// TestDebugQueueSettingsArgs: what is not a setting, a setting with no
// value that needs one, a change with -with and no prompt after it: each
// is a usage error, before anything is sent.
func TestDebugQueueSettingsArgs(t *testing.T) {
	useModel(t, modeltest.New(t))
	for _, c := range []struct {
		args []string
		says string
	}{
		{[]string{"/speed fast", "在吗？"}, `"/speed fast": no such setting`},
		{[]string{"/model", "在吗？"}, `"/model": /model needs a value`},
		{[]string{"-with", "在吗？", "/effort low"}, `-with: effort=low needs a prompt after it`},
		{[]string{"-with", "/cwd /tmp", "!pwd"}, `-with: cwd=/tmp goes with a prompt, not a command`},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "queue"}, c.args...), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("%q: exit code %d, stderr %q, want 2 and %q", c.args, code, stderr.String(), c.says)
		}
	}
}
