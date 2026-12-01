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
  0.000s ← id="1" ReplyReceived: reply 1, 2 items, follow-up
  0.000s ← id="1" ToolStarted: read_file {"path":"go.mod"}
  0.000s ← id="1" ToolDone: read_file, 3 lines
  0.000s ← id="1" RequestSent: request 2, 5 items
  0.000s ← id="1" ReplyReceived: reply 2, 1 item, done
  0.000s ← id="1" TurnComplete: 2 requests, last message "Go 1.25。"
  0.000s → StartTurn "我刚问了什么？"
  0.000s ← reply: started turn 2
  0.000s ← id="2" TurnStarted
  0.000s ← id="2" RequestSent: request 1, 7 items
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
