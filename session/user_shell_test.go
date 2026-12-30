package session

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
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

// TestUserShellBeside: while a turn runs, a command runs beside it, at
// once: no TurnStarted of its own, ShellStarted and ShellDone with the
// turn's id, the submission's in Submission. Its record goes into the
// turn: the turn asks the model once more to carry it, and ends with one
// TurnComplete. The history has the record once. Up to Lesson 51, the
// command did not run: an Error with its id said not idle.
func TestUserShellBeside(t *testing.T) {
	g := gate(modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("看到了。")))
	s := Start(t.Context(), config(g))
	next(t, s) // SessionConfigured
	turn, err := s.StartTurn(t.Context(), "想想")
	if err != nil {
		t.Fatal(err)
	}
	<-g.arrived // the turn is running
	id := shell(t, s, "printf 'hi\\n'")
	var started, done Event
	for done.Msg == nil {
		ev := next(t, s)
		if ev.ID == id { // no event carries the submission's id
			t.Fatalf("while the command runs: %s", describe(ev))
		}
		switch ev.Msg.(type) {
		case TurnComplete, Error:
			t.Fatalf("while the command runs: %s", describe(ev))
		case ShellStarted:
			started = ev
		case ShellDone:
			done = ev
		}
	}
	if m := started.Msg.(ShellStarted); started.ID != turn.TurnID || m.Submission != id {
		t.Errorf("ShellStarted: id %s, %+v; want the turn's id %s, submission %s", started.ID, m, turn.TurnID, id)
	}
	if m := done.Msg.(ShellDone); done.ID != turn.TurnID || m.Submission != id || m.ExitCode != 0 || m.Output != "hi\n" {
		t.Errorf("ShellDone: id %s, %+v; want the turn's id %s, submission %s, exit 0, hi", done.ID, m, turn.TurnID, id)
	}
	close(g.gate)
	if res := complete(t, s, turn.TurnID); res.Err != nil || res.Result.Requests != 2 {
		t.Errorf("TurnComplete = %+v, want 2 requests: one more for the record", res)
	}
	prompts := g.Model.(*modeltest.Model).Prompts()
	last := prompts[len(prompts)-1].Input
	if got := last[len(last)-1].Content[0].Text; !strings.HasPrefix(got, "<user_shell_command>\n<command>\nprintf") {
		t.Errorf("the second request ends with %q, want the record", got)
	}
	var records int
	for _, it := range s.history.ForPrompt() {
		if strings.HasPrefix(it.Content[0].Text, "<user_shell_command>") {
			records++
		}
	}
	if records != 1 {
		t.Errorf("the history has %d records of the command, want 1", records)
	}
}

// TestShutdownStopsUserShell: closing the session stops the command, at
// once. The turn ends with TurnAborted, and the history says the command
// was aborted, as Codex's does; the marker follows.
func TestShutdownStopsUserShell(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	next(t, s) // SessionConfigured
	id := shell(t, s, "sleep 30")
	next(t, s) // TurnStarted
	next(t, s) // ShellStarted
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, id)
	want := "<user_shell_command>\n<command>\nsleep 30\n</command>\n<result>\nExit code: -1\nDuration: 0.0000 seconds\nOutput:\ncommand aborted by user\n</result>\n</user_shell_command>"
	if got := record(s, 2); got != want || record(s, 1) != turnAbortedMarker {
		t.Errorf("recorded:\n%s\nthen:\n%s\nwant:\n%s\nthen the marker", got, record(s, 1), want)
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

// TestUserShellTimeout: a command that runs past its timeout is killed,
// whole group and all: the sleep it left in the background, holding the
// output pipe, would keep it waitDelay longer. It exited 124, and its
// output starts with Codex's words, how long it ran in them. Its turn is
// over as usual: TurnComplete, no error. Lesson 52.
func TestUserShellTimeout(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	const timeout = 200 * time.Millisecond
	id, err := s.Submit(t.Context(), RunUserShellCommand{Command: "sleep 30 & printf 'started\\n'; wait", Timeout: timeout})
	if err != nil {
		t.Fatal(err)
	}
	var done ShellDone
	for done.Command == "" {
		if m, ok := next(t, s).Msg.(ShellDone); ok {
			done = m
		}
	}
	if res := complete(t, s, id); res.Err != nil {
		t.Errorf("TurnComplete = %+v, want no error", res)
	}
	want := fmt.Sprintf("command timed out after %d milliseconds\nstarted\n", done.Duration.Milliseconds())
	if done.ExitCode != 124 || done.Output != want || done.Duration < timeout || done.Duration > timeout+time.Second {
		t.Errorf("ShellDone = %+v, want exit code 124, %q, after %v", done, want, timeout)
	}
	if got := lastRecord(s); !strings.Contains(got, "Exit code: 124\n") || !strings.Contains(got, "Output:\n"+want) {
		t.Errorf("the history ends with %q", got)
	}
}

// TestUserShellTruncated: the model reads as much of a command's output as
// its policy keeps of a tool's: the start and the end, with a line that
// says so. The client gets all of it. The case is Codex's own, 100 tokens of
// seq 1 400 (user_shell_command_output_is_truncated_in_history,
// core/tests/suite/user_shell_cmd.rs); the numbers are not, from Lesson 91 on:
// the server counts 800 tokens there, and Codex 373. Beside a turn, it is that
// turn's model's policy. Lesson 52.
func TestUserShellTruncated(t *testing.T) {
	var all, head, tail strings.Builder
	for i := 1; i <= 400; i++ {
		fmt.Fprintln(&all, i)
		if i <= 25 {
			fmt.Fprintln(&head, i)
		}
		if i >= 376 {
			fmt.Fprintln(&tail, i)
		}
	}
	want := "Output:\nWarning: truncated output (original token count: 800)\nTotal output lines: 400\n\n" +
		head.String() + "…700 tokens truncated…" + tail.String() + "\n</result>"
	check := func(t *testing.T, done ShellDone, record string) {
		t.Helper()
		if done.Output != all.String() {
			t.Errorf("the client gets %d bytes, want all %d", len(done.Output), all.Len())
		}
		if !strings.Contains(record, want) {
			t.Errorf("the record is\n%s\nwant in it\n%s", record, want)
		}
	}
	lookup := func(string) models.Info {
		return models.Info{TruncationPolicy: models.TruncationPolicy{Mode: models.Tokens, Limit: 100}}
	}
	t.Run("a turn of its own", func(t *testing.T) {
		cfg := config(modeltest.New(t))
		cfg.Lookup = lookup
		s := Start(t.Context(), cfg)
		id := shell(t, s, "seq 1 400")
		var done ShellDone
		for done.Command == "" {
			done, _ = next(t, s).Msg.(ShellDone)
		}
		complete(t, s, id)
		check(t, done, lastRecord(s))
	})
	t.Run("beside a turn", func(t *testing.T) {
		g := modeltest.NewGate()
		m := modeltest.New(t, modeltest.Answer("好。").Hold(0, g), modeltest.Answer("看到了。"))
		cfg := config(m)
		cfg.Lookup = lookup
		s := Start(t.Context(), cfg)
		turn := held(t, s, g, "想想")
		_, done := shellDone(t, s, shell(t, s, "seq 1 400"))
		g.Open()
		complete(t, s, turn)
		in := m.Prompts()[1].Input
		check(t, done, in[len(in)-1].Content[0].Text)
	})
}

// TestUserShellKeepsTheOrderWritten: what goes to stderr stays where it
// was written, between two lines of stdout. Codex reads the two apart,
// and puts all of stdout first: the error would come after the file that
// compiled next. Lesson 52.
func TestUserShellKeepsTheOrderWritten(t *testing.T) {
	s := Start(t.Context(), config(modeltest.New(t)))
	complete(t, s, shell(t, s, "echo a.go; echo 'a.go:3: undefined: x' >&2; echo b.go"))
	if got := lastRecord(s); !strings.Contains(got, "Output:\na.go\na.go:3: undefined: x\nb.go\n") {
		t.Errorf("the history ends with %q, want the error between the two files", got)
	}
}
