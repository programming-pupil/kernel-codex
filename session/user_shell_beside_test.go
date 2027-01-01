package session

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 52: a command the user types while a turn runs.

// held starts a turn whose first reply is held at g, and returns its id
// once the request is in.
func held(t *testing.T, s *Session, g *modeltest.Gate, question string) string {
	t.Helper()
	turn, err := s.StartTurn(t.Context(), question)
	if err != nil {
		t.Fatal(err)
	}
	g.Wait(t)
	return turn.TurnID
}

// shellBeside submits a command while a turn runs, and returns its id once it
// runs: Submit only queues it, and the loop takes it when it comes to it.
// Let the turn end before that, and the command takes a turn of its own.
func shellBeside(t *testing.T, s *Session, command string) string {
	t.Helper()
	id := shell(t, s, command)
	for {
		ev := next(t, s)
		if ev.ID == id {
			t.Fatalf("waiting for ShellStarted: %s", describe(ev))
		}
		if m, ok := ev.Msg.(ShellStarted); ok && m.Submission == id {
			return id
		}
	}
}

// waitFor is a command that waits for the file flag, then says late. A
// test lets it go by writing flag. It waits for a minute, give or take: a
// test that is killed halfway leaves it behind, and it must not run for ever.
func waitFor(flag string) string {
	return "i=0; while [ ! -e " + quote(flag) + " ] && [ $i -lt 6000 ]; do i=$((i+1)); sleep 0.01; done; echo late"
}

// release writes flag.
func release(t *testing.T, flag string) {
	t.Helper()
	if err := os.WriteFile(flag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// shellDone reads events up to the ShellDone of submission id, and
// returns it with its event's id. An event with id fails the test: the
// command ran beside a turn, and has no turn of its own.
func shellDone(t *testing.T, s *Session, id string) (string, ShellDone) {
	t.Helper()
	for {
		ev := next(t, s)
		if ev.ID == id {
			t.Fatalf("waiting for ShellDone: %s", describe(ev))
		}
		if m, ok := ev.Msg.(ShellDone); ok && m.Submission == id {
			return ev.ID, m
		}
	}
}

// TestUserShellOutlivesTurn: the turn ends on its own before the command
// does, and the command goes on. Once it is over, ShellDone comes with
// the id of the turn, over by then; its record goes into the history, and
// no turn starts for it. The next turn's first request carries it, before
// the question.
func TestUserShellOutlivesTurn(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("好。").Hold(0, g), modeltest.Answer("嗯。"))
	s := Start(t.Context(), config(m))
	turn := held(t, s, g, "想想")
	flag := filepath.Join(t.TempDir(), "flag")
	id := shellBeside(t, s, waitFor(flag))
	g.Open()
	if res := complete(t, s, turn); res.Err != nil || res.Result.Requests != 1 {
		t.Errorf("TurnComplete = %+v, want 1 request", res)
	}
	release(t, flag)
	evID, done := shellDone(t, s, id)
	if evID != turn || done.Output != "late\n" {
		t.Errorf("ShellDone: id %s, %+v; want the turn's id %s, late", evID, done, turn)
	}
	if got := lastRecord(s); !strings.HasPrefix(got, "<user_shell_command>") || !strings.Contains(got, "Output:\nlate\n") {
		t.Errorf("the history ends with %q, want the record", got)
	}
	again, err := s.StartTurn(t.Context(), "再说")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, again.TurnID)
	in := m.Prompts()[1].Input
	if got := in[len(in)-2].Content[0].Text; !strings.HasPrefix(got, "<user_shell_command>") || in[len(in)-1].Content[0].Text != "再说" {
		t.Errorf("the next turn's request ends with %q, %q; want the record, the question", got, in[len(in)-1].Content[0].Text)
	}
}

// TestInterruptStopsUserShellBeside: interrupting the turn stops the
// command running beside it, at once. ShellDone says it was aborted,
// before TurnAborted; the history has its record before the marker.
func TestInterruptStopsUserShellBeside(t *testing.T) {
	g := modeltest.NewGate()
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("好。").Hold(0, g))))
	turn := held(t, s, g, "想想")
	id := shell(t, s, "sleep 30")
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	evID, done := shellDone(t, s, id)
	if evID != turn || done.ExitCode != -1 || done.Output != "command aborted by user" {
		t.Errorf("ShellDone: id %s, %+v; want the turn's id %s, aborted", evID, done, turn)
	}
	aborted(t, s, turn)
	want := "<user_shell_command>\n<command>\nsleep 30\n</command>\n<result>\nExit code: -1\nDuration: 0.0000 seconds\nOutput:\ncommand aborted by user\n</result>\n</user_shell_command>"
	if record(s, 3) != "想想" || record(s, 2) != want || record(s, 1) != turnAbortedMarker {
		t.Errorf("the history ends with %q, %q, %q; want the question, the record, the marker", record(s, 3), record(s, 2), record(s, 1))
	}
}

// TestInterruptSparesUserShellOfTurnBefore: a command that outlived its
// turn is no later turn's: interrupting one does not stop it.
func TestInterruptSparesUserShellOfTurnBefore(t *testing.T) {
	g1, g2 := modeltest.NewGate(), modeltest.NewGate()
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("好。").Hold(0, g1), modeltest.Answer("嗯。").Hold(0, g2))))
	first := held(t, s, g1, "想想")
	flag := filepath.Join(t.TempDir(), "flag")
	id := shellBeside(t, s, waitFor(flag))
	g1.Open()
	complete(t, s, first)
	second := held(t, s, g2, "再想想")
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	for {
		ev := next(t, s)
		if _, ok := ev.Msg.(ShellDone); ok {
			t.Fatalf("interrupting turn %s: %s", second, describe(ev))
		}
		if _, ok := ev.Msg.(TurnAborted); ok && ev.ID == second {
			break
		}
	}
	release(t, flag)
	if evID, done := shellDone(t, s, id); evID != first || done.ExitCode != 0 || done.Output != "late\n" {
		t.Errorf("ShellDone: id %s, %+v; want turn %s's, exit 0, late", evID, done, first)
	}
}

// TestShutdownStopsUserShellBeside: closing the session stops a command
// that outlived its turn too. Its record goes into the history, aborted,
// before ShutdownComplete.
func TestShutdownStopsUserShellBeside(t *testing.T) {
	g := modeltest.NewGate()
	s := Start(t.Context(), config(modeltest.New(t, modeltest.Answer("好。").Hold(0, g))))
	turn := held(t, s, g, "想想")
	id := shellBeside(t, s, "sleep 30")
	g.Open()
	complete(t, s, turn)
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if evID, done := shellDone(t, s, id); evID != turn || done.ExitCode != -1 {
		t.Errorf("ShellDone: id %s, %+v; want the turn's id %s, aborted", evID, done, turn)
	}
	if ev := next(t, s); !isShutdownComplete(ev) {
		t.Errorf("after ShellDone: %s, want ShutdownComplete", describe(ev))
	}
	if got := lastRecord(s); !strings.Contains(got, "command aborted by user") {
		t.Errorf("the history ends with %q, want the record, aborted", got)
	}
}

// quote is s in single quotes, for a shell.
func quote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func isShutdownComplete(ev Event) bool { _, ok := ev.Msg.(ShutdownComplete); return ok }

// TestUserShellAsTurnEnds holds a turn where it has taken its last look,
// and lets go of its room, but has not reported: Admit's release does not
// return. A command that ran beside it is over just then: its record
// waits for the turn's TurnComplete, and goes into the history, not into
// a turn that asks for nothing more. A command typed just then takes a
// turn of its own.
func TestUserShellAsTurnEnds(t *testing.T) {
	for _, typed := range []bool{false, true} {
		name := map[bool]string{false: "over", true: "typed"}[typed]
		t.Run(name, func(t *testing.T) {
			g := modeltest.NewGate()
			cfg := config(modeltest.New(t, modeltest.Answer("好。").Hold(0, g)))
			ending, letGo := make(chan struct{}), make(chan struct{})
			cfg.Admit = func(_ context.Context, turn string) (func(), error) {
				if turn != "1" {
					return nil, nil
				}
				return func() { close(ending); <-letGo }, nil
			}
			s := Start(t.Context(), cfg)
			turn := held(t, s, g, "想想")
			flag := filepath.Join(t.TempDir(), "flag")
			var id string
			if !typed {
				id = shellBeside(t, s, waitFor(flag))
			}
			g.Open()
			<-ending // the turn has taken its last look
			release(t, flag)
			if typed {
				id = shell(t, s, waitFor(flag))
			}
			for {
				ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
				ev, err := s.NextEvent(ctx)
				cancel()
				if err != nil {
					break // nothing more before the turn reports
				}
				switch ev.Msg.(type) {
				case ShellStarted, ShellDone:
					t.Errorf("before the turn reports: %s", describe(ev))
				}
			}
			close(letGo)
			if res := complete(t, s, turn); res.Result.Requests != 1 {
				t.Errorf("TurnComplete = %+v, want 1 request", res)
			}
			want := turn // the event's id: the turn it ran beside
			if typed {
				want = id // or its own
			}
			for {
				ev := next(t, s)
				if done, ok := ev.Msg.(ShellDone); ok {
					if ev.ID != want || done.Submission != id || done.Output != "late\n" {
						t.Errorf("ShellDone: id %s, %+v; want id %s, submission %s, late", ev.ID, done, want, id)
					}
					break
				}
			}
			if typed {
				// Its own turn ends after ShellDone. Shutting down before
				// that interrupts it, and the history ends with a marker.
				complete(t, s, id)
			}
			if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
				t.Fatal(err)
			}
			if got := lastRecord(s); !strings.Contains(got, "Output:\nlate\n") {
				t.Errorf("the history ends with %q, want the record", got)
			}
		})
	}
}
