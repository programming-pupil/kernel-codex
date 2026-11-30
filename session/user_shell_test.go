package session

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestUserShellRecord: the record of a user shell command is Codex's,
// word for word: these are the two cases of Codex's own tests
// (core/src/user_shell_command_tests.rs).
func TestUserShellRecord(t *testing.T) {
	for _, c := range []struct {
		command, output string
		code            int
		took            time.Duration
		want            string
	}{
		{"echo hi", "hi", 0, time.Second,
			"<user_shell_command>\n<command>\necho hi\n</command>\n<result>\nExit code: 0\nDuration: 1.0000 seconds\nOutput:\nhi\n</result>\n</user_shell_command>"},
		{"false", "combined output wins", 42, 120 * time.Millisecond,
			"<user_shell_command>\n<command>\nfalse\n</command>\n<result>\nExit code: 42\nDuration: 0.1200 seconds\nOutput:\ncombined output wins\n</result>\n</user_shell_command>"},
	} {
		if got := userShellRecord(c.command, c.code, c.took, c.output); got != c.want {
			t.Errorf("record of %q =\n%s\nwant\n%s", c.command, got, c.want)
		}
	}
}

// shell submits a user shell command and returns its id.
func shell(t *testing.T, s *Session, command string) string {
	t.Helper()
	id, err := s.Submit(t.Context(), RunUserShellCommand{Command: command})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// lastRecord is the text of the last item in the history. Call it only
// when no turn is running.
func lastRecord(s *Session) string {
	items := s.history.ForPrompt()
	return items[len(items)-1].Content[0].Text
}

// duration is the one line of a record that differs from run to run.
var duration = regexp.MustCompile(`Duration: [0-9.]+ seconds`)

// TestUserShell: a command takes a turn of its own: TurnStarted,
// ShellStarted, ShellDone, TurnComplete. It fails, and the turn does not:
// the exit code and the output go into the history, stdout and stderr in
// one.
func TestUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "printf 'hi\\n'; printf 'oops\\n' >&2; exit 3")
	if id != "1" {
		t.Fatalf("id = %q, want 1", id)
	}
	want := []string{"1 session.TurnStarted", "1 session.ShellStarted", "1 session.ShellDone", "1 session.TurnComplete"}
	var evs []Event
	for i, w := range want {
		evs = append(evs, next(t, s))
		if got := describe(evs[i]); got != w {
			t.Fatalf("event %d = %s, want %s", i, got, w)
		}
	}
	if done := evs[2].Msg.(ShellDone); done.ExitCode != 3 || done.Output != "hi\noops\n" {
		t.Errorf("ShellDone = %+v, want exit code 3, output hi, oops", done)
	}
	if done := evs[3].Msg.(TurnComplete); done.Err != nil || done.Result.Requests != 0 {
		t.Errorf("TurnComplete = %+v, want no error, no request", done)
	}
	got := duration.ReplaceAllString(lastRecord(s), "Duration: X seconds")
	wantRecord := "<user_shell_command>\n<command>\nprintf 'hi\\n'; printf 'oops\\n' >&2; exit 3\n</command>\n<result>\nExit code: 3\nDuration: X seconds\nOutput:\nhi\noops\n\n</result>\n</user_shell_command>"
	if got != wantRecord {
		t.Errorf("recorded:\n%s\nwant:\n%s", got, wantRecord)
	}
}

// TestUserShellThenAsk: the model reads the command in the next turn. Its
// first request carries the record, before the question.
func TestUserShellThenAsk(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("两行。"))
	s := Start(t.Context(), config(m))
	complete(t, s, shell(t, s, "printf 'a\\nb\\n'"))
	start, err := s.StartTurn(t.Context(), "上面那条命令印了几行？")
	if err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, start.TurnID); done.Err != nil || done.Result.Requests != 1 {
		t.Errorf("TurnComplete = %+v, want one request", done)
	}
	in := m.Prompts()[0].Input
	if len(in) != 3 || !strings.HasPrefix(in[1].Content[0].Text, "<user_shell_command>\n<command>\nprintf") ||
		in[1].Role != "user" || in[2].Content[0].Text != "上面那条命令印了几行？" {
		t.Errorf("request 1 = %d items; want developer, the command's record, the question", len(in))
	}
}

// TestUserShellNotIdle: while a turn runs, a command does not run. An
// Error with its id says which turn is in the way, and nothing else
// carries that id: no TurnStarted, no record in the history. Once the
// turn is over, the same command runs, and the history has it once.
func TestUserShellNotIdle(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好。")))
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	turn, err := s.StartTurn(t.Context(), "想想")
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived // the turn is running
	id := shell(t, s, "printf 'hi\\n'")
	ev := next(t, s)
	for ev.ID != id { // the turn's own events come first
		ev = next(t, s)
	}
	// Errorf, not Fatalf: go on, and let go test -race see the turn too.
	if e, ok := ev.Msg.(Error); !ok || !errors.Is(e.Err, ErrNotIdle) || e.Err.Error() != "not idle: regular turn 1 is running" {
		t.Errorf("first event of the command = %s %+v, want Error: not idle", describe(ev), ev.Msg)
	}
	close(g.gate)
	complete(t, s, turn.TurnID)
	complete(t, s, shell(t, s, "printf 'hi\\n'"))
	var records int
	for _, it := range s.history.ForPrompt() {
		if strings.HasPrefix(it.Content[0].Text, "<user_shell_command>") {
			records++
		}
	}
	if records != 1 || !strings.HasPrefix(lastRecord(s), "<user_shell_command>") {
		t.Errorf("the history has %d records of the command, want 1, the last item", records)
	}
}

// TestShutdownStopsUserShell: closing the session stops the command, at
// once. The turn ends canceled, and the history says the command was
// aborted, as Codex's does.
func TestShutdownStopsUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "sleep 30")
	next(t, s) // TurnStarted
	next(t, s) // ShellStarted
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if done := complete(t, s, id); !errors.Is(done.Err, context.Canceled) {
		t.Errorf("TurnComplete.Err = %v, want context.Canceled", done.Err)
	}
	want := "<user_shell_command>\n<command>\nsleep 30\n</command>\n<result>\nExit code: -1\nDuration: 0.0000 seconds\nOutput:\ncommand aborted by user\n</result>\n</user_shell_command>"
	if got := lastRecord(s); got != want {
		t.Errorf("recorded:\n%s\nwant:\n%s", got, want)
	}
}

// TestUserShellBackground: the shell starts a sleep in the background and
// exits; the sleep holds the output pipe. The command is over all the
// same, waitDelay after the shell exited, with what it wrote.
func TestUserShellBackground(t *testing.T) {
	t.Parallel() // it takes waitDelay
	s := Start(t.Context(), config(modeltest.New(t)))
	id := shell(t, s, "sleep 5 & printf 'started\\n'")
	ctx, cancel := context.WithTimeout(t.Context(), waitDelay+time.Second)
	defer cancel()
	for {
		ev, err := s.NextEvent(ctx)
		if err != nil {
			t.Fatalf("no ShellDone: %v", err)
		}
		if done, ok := ev.Msg.(ShellDone); ok && ev.ID == id {
			if done.ExitCode != 0 || done.Output != "started\n" || done.Duration < waitDelay {
				t.Errorf("ShellDone = %+v, want exit code 0, started, after waitDelay", done)
			}
			return
		}
	}
}
