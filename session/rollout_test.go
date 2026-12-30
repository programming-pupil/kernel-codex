package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/spend"
)

// slowDisk is a Recorder's clock that takes d to tell the time: each line
// it writes takes d, as on a slow disk.
func slowDisk(d time.Duration) func() time.Time {
	return func() time.Time {
		time.Sleep(d)
		return time.Now()
	}
}

// newRollout is a Recorder for a session, its files in a temporary
// folder.
func newRollout(t *testing.T, dir string, now func() time.Time) *rollout.Recorder {
	t.Helper()
	r, err := rollout.New(dir, rollout.SessionMeta{ID: "019b4a2e-0000-7000-8000-000000000038",
		Originator: "kcodex_test", Source: "exec"}, rollout.Options{Now: now})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// fileLine is a line of a rollout file, read back: its type, and what its
// payload says, in short.
type fileLine struct {
	Type    string
	Payload struct {
		Type    string `json:"type"`
		Role    string `json:"role"`
		TurnID  string `json:"turn_id"`
		CallID  string `json:"call_id"`
		Model   string `json:"model"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		LastAgentMessage *string `json:"last_agent_message"`
		Info             *struct {
			Last struct {
				Total int `json:"total_tokens"`
			} `json:"last_token_usage"`
		} `json:"info"`
	}
}

// String is the line in one line: "event_msg task_started 1",
// "response_item message user 想想", ...
func (l fileLine) String() string {
	p := l.Payload
	s := l.Type + " " + p.Type
	switch {
	case l.Type == rollout.TurnContextLine:
		s = l.Type + " " + p.Model
	case p.Role != "":
		s += " " + p.Role + " " + strings.SplitN(p.Content[0].Text, "\n", 2)[0]
	case p.CallID != "":
		s += " " + p.CallID
	case p.Info != nil:
		s += fmt.Sprintf(" %d", p.Info.Last.Total)
	}
	if p.TurnID != "" && l.Type == rollout.EventMsgLine {
		s += " " + p.TurnID
	}
	return s
}

// readRollout reads the file at path, a line each; none if there is no
// file.
func readRollout(t *testing.T, path string) []fileLine {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []fileLine
	for _, s := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
		var l rollout.Line
		var f fileLine
		if err := json.Unmarshal([]byte(s), &l); err != nil {
			t.Fatalf("not a line: %q", s)
		}
		if l.Type == spend.RecordLine {
			continue // what each request cost: TestSpentFile
		}
		f.Type = l.Type
		if err := json.Unmarshal(l.Payload, &f.Payload); err != nil {
			t.Fatalf("payload: %v", err)
		}
		out = append(out, f)
	}
	return out
}

func describeLines(ls []fileLine) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.String()
	}
	return out
}

// withUsage is reply r, its Completed carrying usage of total tokens.
func withUsage(r modeltest.Reply, total int) modeltest.Reply {
	last := len(r.Events) - 1
	c := r.Events[last].(codexapi.Completed)
	c.Usage = &codexapi.Usage{InputTokens: total - 10, OutputTokens: 10, TotalTokens: total}
	r.Events[last] = c
	return r
}

// TestRolloutFile: a turn that calls a tool, written down. The session's
// line first, then the instructions, which wait for the file; then the
// turn: its start, its settings, the items in the order the history got
// them, the usage of each reply, its end.
func TestRolloutFile(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 150),
	)
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), nil)
	s := Start(t.Context(), cfg)
	start, err := s.StartTurn(t.Context(), "查一下")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"session_meta ",
		"response_item message developer 回答只用一句话。",
		"event_msg task_started 1",
		"turn_context gpt-6-luna",
		"response_item message user 查一下",
		"response_item function_call call_1",
		"event_msg token_count 120",
		"response_item function_call_output call_1",
		"response_item message assistant 找到了。",
		"event_msg token_count 150",
		"event_msg task_complete 1",
	}
	got := describeLines(readRollout(t, cfg.Rollout.Path()))
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("file:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestRolloutWriteFirst: whatever a client reads, the file has by then.
// The disk is slow, a few milliseconds a line: a session that told first
// and wrote after would be caught at once.
func TestRolloutWriteFirst(t *testing.T) {
	m := modeltest.New(t,
		withUsage(modeltest.Calls(modeltest.Call("call_1", "lookup", `{"q":"a"}`)), 120),
		withUsage(modeltest.Answer("找到了。"), 150),
	)
	cfg := config(m)
	cfg.Rollout = newRollout(t, t.TempDir(), slowDisk(3*time.Millisecond))
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	if _, err := s.StartTurn(t.Context(), "查一下"); err != nil {
		t.Fatal(err)
	}
	for {
		ev := next(t, s)
		lines := readRollout(t, cfg.Rollout.Path())
		var want []string
		if it, ok := persisted(ev); ok {
			b, err := json.Marshal(it.Payload)
			if err != nil {
				t.Fatal(err)
			}
			var f fileLine
			f.Type = it.Type
			_ = json.Unmarshal(b, &f.Payload)
			want = append(want, f.String())
		}
		if e, ok := ev.Msg.(TurnEvent); ok {
			if r, ok := e.Event.(engine.ReplyReceived); ok {
				for _, it := range r.Reply.Output {
					want = append(want, "response_item "+it.Type)
				}
			}
		}
		has := strings.Join(describeLines(lines), "\n")
		for _, w := range want {
			if !strings.Contains(has, w) {
				t.Errorf("%s read, the file has no %q yet:\n%s", describe(ev), w, has)
			}
		}
		if _, ok := ev.Msg.(TurnComplete); ok {
			return
		}
	}
}

// TestRolloutNoTurn: a session that never starts a turn leaves no file.
func TestRolloutNoTurn(t *testing.T) {
	dir := t.TempDir()
	cfg := config(modeltest.New(t))
	cfg.Rollout = newRollout(t, dir, nil)
	s := Start(t.Context(), cfg)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%d entries in the sessions folder, want none", len(entries))
	}
}

// TestRolloutInterrupted: a turn stopped. By the time TurnAborted is read,
// the file has the marker, and the turn_aborted line after it.
func TestRolloutInterrupted(t *testing.T) {
	g := gate(modeltest.New(t)) // the gate never opens
	cfg := config(g)
	cfg.Rollout = newRollout(t, t.TempDir(), slowDisk(time.Millisecond))
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	if _, err := s.StartTurn(t.Context(), "想想"); err != nil {
		t.Fatal(err)
	}
	<-g.arrived
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, "1")
	got := describeLines(readRollout(t, cfg.Rollout.Path()))
	tail := got[len(got)-2:]
	if tail[0] != "response_item message user <turn_aborted>" || tail[1] != "event_msg turn_aborted 1" {
		t.Errorf("the file ends with %q, want the marker, then turn_aborted", tail)
	}
}

// TestRolloutSaveFails: the sessions folder cannot be made: a file is in
// its way. The turn goes on, and ends with a warning, in Codex's words,
// before TurnComplete. Nothing is lost: once the folder can be made, the
// next turn writes the first one's lines too.
func TestRolloutSaveFails(t *testing.T) {
	home := t.TempDir()
	blocker := filepath.Join(home, rollout.SubDir)
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"))
	cfg := config(m)
	cfg.Rollout = newRollout(t, blocker, nil)
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })

	got := lastTwo(t, s, "第一个问题")
	if !strings.HasPrefix(got[0], "Warning: Failed to save the conversation transcript; kcodex will continue retrying. Error: ") {
		t.Errorf("turn 1 ends with %q, want the warning, then TurnComplete", got)
	}
	if _, err := os.Stat(cfg.Rollout.Path()); err == nil {
		t.Fatal("a file, with a file in the way of its folder")
	}

	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	if got := lastTwo(t, s, "第二个问题"); strings.HasPrefix(got[0], "Warning") {
		t.Errorf("turn 2 ends with %q: no warning wanted", got)
	}
	lines := strings.Join(describeLines(readRollout(t, cfg.Rollout.Path())), "\n")
	for _, w := range []string{"user 第一个问题", "task_complete 1", "user 第二个问题", "task_complete 2"} {
		if !strings.Contains(lines, w) {
			t.Errorf("the file has no %q:\n%s", w, lines)
		}
	}
}

// TestRolloutCloseFails: a session that shuts down with lines it still
// cannot write says so: ShutdownAndWait returns the error.
func TestRolloutCloseFails(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), rollout.SubDir)
	if err := os.WriteFile(blocker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := config(modeltest.New(t, modeltest.Answer("一。")))
	cfg.Rollout = newRollout(t, blocker, nil)
	s := Start(t.Context(), cfg)
	lastTwo(t, s, "第一个问题")
	if err := s.ShutdownAndWait(t.Context()); err == nil {
		t.Error("ShutdownAndWait = nil, want the error of the lines never written")
	}
}

// lastTwo runs a turn, and returns its last two events; a warning as
// "Warning: " and its message.
func lastTwo(t *testing.T, s *Session, text string) []string {
	t.Helper()
	start, err := s.StartTurn(t.Context(), text)
	if err != nil {
		t.Fatal(err)
	}
	var evs []string
	for {
		ev := next(t, s)
		if ev.ID != start.TurnID {
			continue
		}
		d := describe(ev)
		if e, ok := ev.Msg.(TurnEvent); ok {
			if w, ok := e.Event.(engine.Warning); ok {
				d = "Warning: " + w.Message
			}
		}
		evs = append(evs, d)
		if _, ok := ev.Msg.(TurnComplete); ok {
			return evs[len(evs)-2:]
		}
	}
}

// TestRolloutPolicy: which events are written, and which are not. Codex's
// policy.rs decides the same, event by event.
func TestRolloutPolicy(t *testing.T) {
	usage := &codexapi.Usage{TotalTokens: 42}
	for _, tt := range []struct {
		msg  Msg
		want string // the payload's type; "" for not written
	}{
		{SessionConfigured{}, ""},
		{TurnStarted{}, "task_started"},
		{TurnEvent{engine.RequestSent{}}, ""},
		{TurnEvent{engine.ItemReceived{}}, ""},
		{TurnEvent{engine.ReplyReceived{Reply: &codexapi.Response{Usage: usage}}}, "token_count"},
		{TurnEvent{engine.ReplyReceived{Reply: &codexapi.Response{}}}, ""},
		{TurnEvent{engine.ToolStarted{}}, ""},
		{TurnEvent{engine.ToolDone{}}, ""},
		{TurnEvent{engine.InputRecorded{}}, ""},
		{TurnEvent{engine.Preempted{}}, ""},
		{TurnEvent{engine.Retrying{}}, ""},
		{TurnEvent{engine.RetryPreempted{}}, ""},
		{TurnEvent{engine.FellBack{}}, ""},
		{TurnEvent{engine.Rerouted{}}, ""},
		{TurnEvent{engine.SafetyBuffering{}}, ""},
		{TurnEvent{engine.VerificationRecommended{}}, ""},
		{TurnEvent{engine.Warning{}}, ""},
		{TurnComplete{}, "task_complete"},
		{TurnAborted{Reason: Interrupted}, "turn_aborted"},
		{ShutdownComplete{}, ""},
		{ShellStarted{}, ""},
		{ShellDone{}, ""},
		{Error{}, ""},
		{SettingsApplied{}, "thread_settings_applied"},
	} {
		it, ok := persisted(Event{ID: "1", Msg: tt.msg})
		got := ""
		if ok {
			b, _ := json.Marshal(it.Payload)
			var p struct{ Type string }
			_ = json.Unmarshal(b, &p)
			got = p.Type
		}
		if got != tt.want {
			t.Errorf("%T: written as %q, want %q", tt.msg, got, tt.want)
		}
	}
}
