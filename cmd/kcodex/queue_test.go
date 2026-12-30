package main

import (
	"bytes"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// stillClock makes debug queue's clock stand still for the rest of the
// test, so its output is the same every time.
func stillClock(t *testing.T) {
	t.Helper()
	saved := since
	since = func(time.Time) func() time.Duration { return func() time.Duration { return 0 } }
	t.Cleanup(func() { since = saved })
}

// TestDebugQueue: two turns in one session. Each StartTurn is answered
// with its turn's id; every event of the turn carries it; the first event
// answers no submission; Shutdown has an id of its own, and so does
// ShutdownComplete.
func TestDebugQueue(t *testing.T) {
	useModel(t, modeltest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我看看 go.mod。"),
			modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("Go 1.25。"),
		modeltest.Answer("上一个问题问的是 Go 版本。"),
	))
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "要求哪个 Go 版本？", "我刚问了什么？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → StartTurn "要求哪个 Go 版本？"
  0.000s ← reply: started turn 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" RequestSent: request 1, 2 items
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 1, 2 items, follow-up
  0.000s ← id="1" ToolStarted: read_file {"path":"go.mod"}
  0.000s ← id="1" ToolDone: read_file, 3 lines
  0.000s ← id="1" RequestSent: request 2, 5 items
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 2, 1 item, done
  0.000s ← id="1" TurnComplete: 2 requests, last message "Go 1.25。"
  0.000s → StartTurn "我刚问了什么？"
  0.000s ← reply: started turn 2
  0.000s ← id="2" TurnStarted
  0.000s ← id="2" RequestSent: request 1, 7 items
  0.000s ← id="2" Spent: not said (not reported)
  0.000s ← id="2" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="2" TurnComplete: 1 request, last message "上一个问题问的是 Go 版本。"
  0.000s → Shutdown, id 3
  0.000s ← id="3" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

// TestDebugQueueBusy: a second StartTurn while the turn runs is answered at
// once, not started, and its id is used up: Shutdown gets 3. The fake
// model holds its reply until that answer is out, as a real one, still
// thinking, would.
func TestDebugQueueBusy(t *testing.T) {
	stdout := &watchWriter{want: "not idle", seen: make(chan struct{})}
	useModel(t, &held{Model: modeltest.New(t, modeltest.Answer("好。")), until: stdout.seen})
	stillClock(t)
	workDir(t)
	var stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "-x", "busy", "在吗？"}, stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	for _, s := range []string{
		"→ StartTurn \"在吗？\"\n  0.000s ← reply: started turn 1\n",
		"→ StartTurn \"在吗？\", again, while turn 1 runs\n  0.000s ← reply: not started, not idle\n",
		"→ Shutdown, id 3\n  0.000s ← id=\"3\" ShutdownComplete\n",
	} {
		if !strings.Contains(stdout.String(), s) {
			t.Errorf("output is missing %q:\n%s", s, stdout.String())
		}
	}
}

// watchWriter keeps what is written to it, and closes seen once want is
// among it.
type watchWriter struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	want string
	seen chan struct{}
	shut bool
}

func (w *watchWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.buf.Write(p)
	if !w.shut && strings.Contains(w.buf.String(), w.want) {
		close(w.seen)
		w.shut = true
	}
	return n, err
}

func (w *watchWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

// held is a model that answers only once until is closed.
type held struct {
	model.Model
	until <-chan struct{}
}

func (h *held) Stream(ctx context.Context, p model.Prompt) (model.Stream, error) {
	select {
	case <-h.until:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return h.Model.Stream(ctx, p)
}

// TestDebugQueueShell: "!" makes an argument a user shell command. It
// takes a turn of its own, with no request; the next turn's request
// carries what it did, one item more, and the model answers at once.
func TestDebugQueueShell(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("两行。"))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "!printf 'a\\nb\\n'", "上面那条命令印了几行？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → RunUserShellCommand "printf 'a\\nb\\n'", id 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" ShellStarted: printf 'a\nb\n'
  0.000s ← id="1" ShellDone: exit 0, 2 lines
  0.000s ← id="1" TurnComplete
  0.000s → StartTurn "上面那条命令印了几行？"
  0.000s ← reply: started turn 2
  0.000s ← id="2" TurnStarted
  0.000s ← id="2" RequestSent: request 1, 3 items
  0.000s ← id="2" Spent: not said (not reported)
  0.000s ← id="2" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="2" TurnComplete: 1 request, last message "两行。"
  0.000s → Shutdown, id 3
  0.000s ← id="3" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
	if in := m.Prompts()[0].Input; !strings.HasPrefix(in[1].Content[0].Text, "<user_shell_command>\n<command>\nprintf 'a\\nb\\n'\n") {
		t.Errorf("request 1, item 1 = %q, want the command's record", in[1].Content[0].Text)
	}
}

// TestDebugQueueInterrupt: -x interrupt stops the first command as soon as
// it runs: ShellDone says it was aborted, and TurnAborted ends its turn.
// The session goes on; the next turn's request carries the command's
// record and the marker after it, one item more each.
func TestDebugQueueInterrupt(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("被打断了，退出码 -1。"))
	useModel(t, m)
	stillClock(t)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "-x", "interrupt", "!sleep 30", "上一条命令跑完了吗？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → RunUserShellCommand "sleep 30", id 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" ShellStarted: sleep 30
  0.000s → Interrupt, id 2
  0.000s ← id="1" ShellDone: exit -1, 1 line
  0.000s ← id="1" TurnAborted: interrupted
  0.000s → StartTurn "上一条命令跑完了吗？"
  0.000s ← reply: started turn 3
  0.000s ← id="3" TurnStarted
  0.000s ← id="3" RequestSent: request 1, 4 items
  0.000s ← id="3" Spent: not said (not reported)
  0.000s ← id="3" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="3" TurnComplete: 1 request, last message "被打断了，退出码 -1。"
  0.000s → Shutdown, id 4
  0.000s ← id="4" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
	in := m.Prompts()[0].Input
	if got := in[1].Content[0].Text; !strings.Contains(got, "Exit code: -1") || !strings.Contains(got, "command aborted by user") {
		t.Errorf("request 1, item 1 = %q, want the command's record, aborted", got)
	}
	if got := in[2].Content[0].Text; !strings.HasPrefix(got, "<turn_aborted>\n") {
		t.Errorf("request 1, item 2 = %q, want the marker", got)
	}
}

// TestDebugQueueSteer: -x steer submits the first prompt with
// StartOrSteer, and the second once the first request is out: it goes
// into turn 1. The fake model holds its first reply until that answer is
// out. Request 2 carries it after the call and its result, InputRecorded
// right before; one turn, one TurnComplete, and Shutdown gets id 3.
func TestDebugQueueSteer(t *testing.T) {
	stdout := &watchWriter{want: "steered into turn 1", seen: make(chan struct{})}
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "list_dir", `{"path":"."}`)),
		modeltest.Answer("只有 go.mod，共 1 个。"),
	)
	useModel(t, &held{Model: m, until: stdout.seen})
	stillClock(t)
	workDir(t)
	var stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "-x", "steer", "列出当前目录里的文件。", "只要 go 开头的，再说一共几个。"}, stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → StartOrSteer "列出当前目录里的文件。"
  0.000s ← reply: started turn 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" RequestSent: request 1, 2 items
  0.000s → StartOrSteer "只要 go 开头的，再说一共几个。"
  0.000s ← reply: steered into turn 1
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 1, 1 item, follow-up
  0.000s ← id="1" ToolStarted: list_dir {"path":"."}
  0.000s ← id="1" ToolDone: list_dir, 2 lines
  0.000s ← id="1" InputRecorded: user "只要 go 开头的，再说一共几个。"
  0.000s ← id="1" RequestSent: request 2, 5 items
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 2, 1 item, done
  0.000s ← id="1" TurnComplete: 2 requests, last message "只有 go.mod，共 1 个。"
  0.000s → Shutdown, id 3
  0.000s ← id="3" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
	in := m.Prompts()[1].Input
	if last := in[len(in)-1]; last.Role != "user" || last.Content[0].Text != "只要 go 开头的，再说一共几个。" {
		t.Errorf("request 2 ends with %+v, want what was steered in", last)
	}
}

// TestDebugQueueBeside: -x beside submits the command once the first
// request is out. It runs at once, with no turn of its own: ShellStarted
// and ShellDone carry id 1, the turn's, and say submission 2. The fake
// model holds its first reply until then. Turn 1 asks once more, for the
// command's record, and there is one TurnComplete. Lesson 52.
func TestDebugQueueBeside(t *testing.T) {
	stdout := &watchWriter{want: "ShellDone", seen: make(chan struct{})}
	m := modeltest.New(t, modeltest.Answer("好的。"), modeltest.Answer("两行。"), modeltest.Answer("是。"))
	useModel(t, &held{Model: m, until: stdout.seen})
	stillClock(t)
	workDir(t)
	var stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "-x", "beside", "等我跑条命令。", "!printf 'a\\nb\\n'", "一共两行？"}, stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `  0.000s ← id=""  SessionConfigured: model gpt-6-luna, tools read_file, list_dir
  0.000s → StartTurn "等我跑条命令。"
  0.000s ← reply: started turn 1
  0.000s ← id="1" TurnStarted
  0.000s ← id="1" RequestSent: request 1, 2 items
  0.000s → RunUserShellCommand "printf 'a\\nb\\n'", id 2
  0.000s ← id="1" ShellStarted: printf 'a\nb\n' (submission 2)
  0.000s ← id="1" ShellDone: exit 0, 2 lines (submission 2)
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="1" InputRecorded: user "<user_shell_command>\n<co…"
  0.000s ← id="1" RequestSent: request 2, 4 items
  0.000s ← id="1" Spent: not said (not reported)
  0.000s ← id="1" ReplyReceived: reply 2, 1 item, done
  0.000s ← id="1" TurnComplete: 2 requests, last message "两行。"
  0.000s → StartTurn "一共两行？"
  0.000s ← reply: started turn 3
  0.000s ← id="3" TurnStarted
  0.000s ← id="3" RequestSent: request 1, 6 items
  0.000s ← id="3" Spent: not said (not reported)
  0.000s ← id="3" ReplyReceived: reply 1, 1 item, done
  0.000s ← id="3" TurnComplete: 1 request, last message "是。"
  0.000s → Shutdown, id 4
  0.000s ← id="4" ShutdownComplete
  0.000s ← NextEvent: session closed
`
	if got := stdout.String(); got != want {
		t.Errorf("output:\n%s\nwant:\n%s", got, want)
	}
}

// TestDebugQueueBesideNeedsCommand: -x beside needs a prompt, then a
// command.
func TestDebugQueueBesideNeedsCommand(t *testing.T) {
	useModel(t, modeltest.New(t))
	for _, args := range [][]string{{"在吗？"}, {"在吗？", "在吗？", "!ls"}, {"!ls", "在吗？"}} {
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "queue", "-x", "beside"}, args...), &stdout, &stderr); code != 2 || !strings.Contains(stderr.String(), "-x beside starts with a prompt, then a command") {
			t.Errorf("%q: exit code = %d, stderr = %q", args, code, stderr.String())
		}
	}
}

// TestDebugQueueSteerCommand: -x steer takes no command.
func TestDebugQueueSteerCommand(t *testing.T) {
	useModel(t, modeltest.New(t))
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "queue", "-x", "steer", "在吗？", "!ls"}, &stdout, &stderr); code != 2 {
		t.Errorf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr.String(), "-x steer takes prompts, not commands") {
		t.Errorf("stderr = %q", stderr.String())
	}
}
