//go:build unix

package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 54: the commands of a session run in the user's shell, bash here,
// in a home of the test's (shelltest).

// bashConfig is execConfig, for a user of bash with these startup files.
func bashConfig(t *testing.T, m *modeltest.Model, files map[string]string) Config {
	t.Helper()
	cfg, _ := execConfig(t, m)
	cfg.ID = "s-1"
	cfg.Shell = shelltest.Need(t, usershell.Bash)
	cfg.CommandEnv = shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, files))}
	cfg.SnapshotDir = filepath.Join(t.TempDir(), "shell_snapshots")
	return cfg
}

// snapshotReady waits for the session's snapshot.
func snapshotReady(t *testing.T, s *Session) {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); s.snapshots.Ready(s.Config().Cwd) == nil; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no snapshot")
		}
	}
}

// ran is a model that calls exec_command once for each of args, and a
// function that says what the calls answered, after their "Output:" line.
func ran(t *testing.T, args ...map[string]any) (*modeltest.Model, func(*Session) []string) {
	t.Helper()
	var replies []modeltest.Reply
	for i, a := range args {
		b, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		replies = append(replies, modeltest.Calls(modeltest.Call("call_"+string(rune('1'+i)), "exec_command", string(b))))
	}
	return modeltest.New(t, append(replies, modeltest.Answer("好。"))...), func(s *Session) []string {
		var out []string
		for _, it := range s.history.ForPrompt() {
			if it.Type == "function_call_output" {
				_, text, ok := strings.Cut(it.Output, "Output:\n")
				if !ok {
					text = it.Output
				}
				out = append(out, text)
			}
		}
		return out
	}
}

var bashFiles = map[string]string{
	".bash_profile": "export DEMO_LOGIN=1\n",
	".bashrc":       "export DEMO_RC=1 PAGER=less\nalias hi='echo alias says hi'\n",
}

const show = `hi; echo "${DEMO_LOGIN-0} ${DEMO_RC-0} $PAGER"`

// TestShellSnapshot: the model's commands and the user's have what the
// startup files set up; the model's keep the pager kcodex gives them. The
// file goes with the session.
func TestShellSnapshot(t *testing.T) {
	m, answers := ran(t, map[string]any{"cmd": show}, map[string]any{"cmd": show, "tty": true},
		map[string]any{"cmd": "hi 2>/dev/null; echo ${DEMO_RC-0}", "shell": "sh"},
		map[string]any{"cmd": "echo ${DEMO_RC-0}", "login": false})
	cfg := bashConfig(t, m, bashFiles)
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	snapshotReady(t, s)
	turn(t, s, "打个招呼")
	want := []string{"alias says hi\n1 1 cat\n", "alias says hi\r\n1 1 cat\r\n", "1\n", "0\n"}
	if got := answers(s); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("the model's commands: %q, want %q", got, want)
	}
	complete(t, s, shell(t, s, show))
	if got := lastRecord(s); !strings.Contains(got, "Output:\nalias says hi\n1 1 less\n") {
		t.Errorf("the user's command: %q", got)
	}
	if files, _ := filepath.Glob(filepath.Join(cfg.SnapshotDir, "s-1.*.sh")); len(files) != 1 {
		t.Errorf("files: %q", files)
	}
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if files, _ := filepath.Glob(filepath.Join(cfg.SnapshotDir, "*")); len(files) != 0 {
		t.Errorf("left: %q", files)
	}
}

// TestShellBesideATurn: a command the user types while a turn runs has the
// snapshot too.
func TestShellBesideATurn(t *testing.T) {
	g := modeltest.NewGate()
	s := Start(t.Context(), bashConfig(t, modeltest.New(t, modeltest.Answer("好。").Hold(0, g), modeltest.Answer("看到了。")), bashFiles))
	defer shutdown(s)
	snapshotReady(t, s)
	id := held(t, s, g, "想想")
	if _, done := shellDone(t, s, shellBeside(t, s, show)); done.Output != "alias says hi\n1 1 less\n" {
		t.Errorf("got %q", done.Output)
	}
	g.Open()
	complete(t, s, id)
}

// TestShellWithoutSnapshot: with none taken, a command runs in a login
// shell, which has not read ~/.bashrc; with none of these allowed, in one
// that has read nothing, and a call that asks for one is refused. The
// user's command runs in one all the same.
func TestShellWithoutSnapshot(t *testing.T) {
	const line = `echo "${DEMO_LOGIN-0} ${DEMO_RC-0}"`
	for _, tt := range []struct {
		name string
		no   bool
		want []string
	}{
		{"login", false, []string{"1 0\n", "1 0\n"}},
		{"no login", true, []string{"0 0\n", "error: login shell is disabled by config; omit `login` or set it to false."}},
	} {
		m, answers := ran(t, map[string]any{"cmd": line}, map[string]any{"cmd": line, "login": true})
		cfg := bashConfig(t, m, bashFiles)
		cfg.SnapshotDir, cfg.NoLoginShell = "", tt.no
		s := Start(t.Context(), cfg)
		defer shutdown(s)
		turn(t, s, "看看")
		if got := answers(s); strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("%s: %q, want %q", tt.name, got, tt.want)
		}
		complete(t, s, shell(t, s, line))
		if got := lastRecord(s); !strings.Contains(got, "Output:\n1 0\n") {
			t.Errorf("%s: the user's command: %q", tt.name, got)
		}
	}
}

// TestShellSnapshotNotWaitedFor: a command does not wait for startup files
// that take long, nor does the end of the session.
func TestShellSnapshotNotWaitedFor(t *testing.T) {
	m, answers := ran(t, map[string]any{"cmd": "echo ${DEMO_RC-0}"})
	cfg := bashConfig(t, m, map[string]string{".bashrc": "echo $$ > ~/pid; sleep 60; export DEMO_RC=1\n"})
	s := Start(t.Context(), cfg)
	start := time.Now()
	turn(t, s, "看看")
	if got := answers(s); len(got) != 1 || got[0] != "0\n" {
		t.Errorf("got %q", got)
	}
	if err := within(t, "ShutdownAndWait", func() error { return s.ShutdownAndWait(t.Context()) }); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 9*time.Second { // the snapshot's own timeout is 10 s
		t.Errorf("took %v", d)
	}
}

// TestShellSnapshotWarning: when the startup files leave no snapshot, the
// client hears why, and the commands run in login shells.
func TestShellSnapshotWarning(t *testing.T) {
	s := Start(t.Context(), bashConfig(t, modeltest.New(t), map[string]string{".bashrc": "exit 1\n"}))
	defer shutdown(s)
	for {
		ev, ok := next(t, s).Msg.(TurnEvent)
		if !ok {
			continue
		}
		w, ok := ev.Event.(engine.Warning)
		if want := "commands run without a shell snapshot, as login shells: the shell ended before it had said what its startup files set up"; !ok || w.Message != want {
			t.Errorf("got %+v, want the warning %q", ev.Event, want)
		}
		return
	}
}

// TestShellZero: a program that names no shell has none of this: its
// commands run with /bin/sh -c, and the model is offered neither shell nor
// login.
func TestShellZero(t *testing.T) {
	m, answers := ran(t, map[string]any{"cmd": `echo "$0 ${DEMO_LOGIN-0}"`})
	home := shelltest.Home(t, map[string]string{".profile": "export DEMO_LOGIN=1\n"})
	cfg, _ := execConfig(t, m)
	cfg.CommandEnv = shellenv.Env{Base: shelltest.Env(t, home)}
	cfg.SnapshotDir = filepath.Join(home, "shell_snapshots")
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	turn(t, s, "看看")
	if got := answers(s); len(got) != 1 || got[0] != "/bin/sh 0\n" {
		t.Errorf("got %q", got)
	}
	if p := string(m.Prompts()[0].Tools[0].Parameters); strings.Contains(p, `"login"`) || strings.Contains(p, `"shell"`) {
		t.Errorf("offered: %s", p)
	}
	if _, err := os.Stat(cfg.SnapshotDir); !os.IsNotExist(err) {
		t.Error("a folder for snapshots nobody takes:", err)
	}
}
