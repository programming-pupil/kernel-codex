//go:build unix

package session

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/models"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/tools/unifiedexec"
)

// Lesson 50: the commands the model starts are the session's. Real
// processes: each test ends its session, which stops them.

// execConfig is config(m) with exec_command and write_stdin, run in a
// temp dir, which it returns too.
func execConfig(t *testing.T, m *modeltest.Model) (Config, string) {
	cfg := config(m)
	r := tools.MustRegistry(tools.ExecCommand(), tools.WriteStdin())
	cfg.Engine.Tools = r.Specs()
	cfg.Engine.RunTool = nil
	cfg.Engine.RunCall = r.RunCall
	cfg.Engine.Parallel = r.Parallel
	cfg.Engine.FinishesOnCancel = r.FinishesOnCancel
	cfg.Cwd = t.TempDir()
	return cfg, cfg.Cwd
}

// startedCommand waits for the session to keep a command, and for the
// command to write its PID, the group's, to the file pid in dir.
func startedCommand(t *testing.T, s *Session, dir string) int {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(filepath.Join(dir, "pid"))
		if pid, perr := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && perr == nil && len(s.BackgroundTerminals()) == 1 {
			return pid
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the command did not start")
	return 0
}

// shutdown ends s and waits for it: for its commands too.
func shutdown(s *Session) { _ = s.ShutdownAndWait(context.Background()) }

// gone waits a little for group pgid to be gone, and says whether it is.
func gone(pgid int) bool {
	deadline := time.Now().Add(2 * time.Second)
	for syscall.Kill(-pgid, 0) == nil {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// TestInterruptLeavesTheCommandRunning: the user stops the turn while
// exec_command waits. The command runs on; the call's answer says so,
// with its session, and so does the marker. CleanBackgroundTerminals
// stops it.
func TestInterruptLeavesTheCommandRunning(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo $$ > pid; sleep 30"}`)))
	cfg, dir := execConfig(t, m)
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	next(t, s) // SessionConfigured
	start, err := s.StartTurn(t.Context(), "跑一下迁移")
	if err != nil {
		t.Fatal(err)
	}
	pgid := startedCommand(t, s, dir)
	if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
		t.Fatal(err)
	}
	aborted(t, s, start.TurnID)

	items := s.history.ForPrompt()
	out := items[len(items)-2]
	if out.Type != "function_call_output" ||
		!regexp.MustCompile(`^Wall time: \d+\.\d seconds\naborted by user\nProcess running with session ID 1000$`).MatchString(out.Output) {
		t.Errorf("the call's answer: %s", item(out))
	}
	if got := record(s, 1); got != turnAbortedRunning {
		t.Errorf("marker %q, want the one that says commands may still run", got)
	}
	want := []unifiedexec.Info{{ID: 1000, Command: "echo $$ > pid; sleep 30", Running: true}}
	if got := s.BackgroundTerminals(); !slices.Equal(got, want) {
		t.Errorf("BackgroundTerminals = %v, want %v", got, want)
	}
	if syscall.Kill(-pgid, 0) != nil {
		t.Fatal("stopping the turn stopped the command")
	}

	if err := s.CleanBackgroundTerminalsAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !gone(pgid) {
		t.Error("CleanBackgroundTerminals left the command running")
	}
	if got := s.BackgroundTerminals(); len(got) != 0 {
		t.Errorf("BackgroundTerminals = %v after CleanBackgroundTerminals", got)
	}
}

// TestShutdownStopsTheCommands: the session's end stops its commands, and
// waits for them.
func TestShutdownStopsTheCommands(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo $$ > pid; sleep 30","yield_time_ms":250}`)),
		modeltest.Answer("在后台跑着。"))
	cfg, dir := execConfig(t, m)
	s := Start(t.Context(), cfg)
	next(t, s)
	start, err := s.StartTurn(t.Context(), "后台跑个任务")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)
	pgid := startedCommand(t, s, dir)
	if err := s.ShutdownAndWait(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !gone(pgid) {
		t.Error("the command outlived its session")
	}
}

// TestNextTurnPollsTheCommand: a command started in one turn, polled in
// the next; it ran in the session's working directory.
func TestNextTurnPollsTheCommand(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"pwd -P; sleep 1; echo done","yield_time_ms":250}`)),
		modeltest.Answer("还在跑。"),
		modeltest.Calls(modeltest.Call("call_2", "write_stdin", `{"session_id":1000}`)),
		modeltest.Answer("跑完了。"))
	cfg, dir := execConfig(t, m)
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	next(t, s)
	for _, q := range []string{"跑一下", "好了吗"} {
		start, err := s.StartTurn(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		if done := complete(t, s, start.TurnID); done.Err != nil {
			t.Fatal(done.Err)
		}
	}
	var outs []string
	for _, it := range s.history.ForPrompt() {
		if it.Type == "function_call_output" {
			outs = append(outs, it.Output)
		}
	}
	real, _ := filepath.EvalSymlinks(dir)
	if len(outs) != 2 ||
		!strings.Contains(outs[0], "Process running with session ID 1000\n") || !strings.HasSuffix(outs[0], "Output:\n"+real+"\n") ||
		!strings.Contains(outs[1], "Process exited with code 0\n") || !strings.HasSuffix(outs[1], "Output:\ndone\n") {
		t.Errorf("answers %q", outs)
	}
}

// TestShellDisabledModelGetsNoShell: a model whose catalog entry says
// shell_type "disabled" is sent no shell tool, and a call to one is to a
// tool it does not have; the other tools stay. The same session's next
// turn, on a model with a shell, has them again.
func TestShellDisabledModelGetsNoShell(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo hi"}`)),
		modeltest.Answer("没有 shell。"),
		modeltest.Answer("有 shell。"))
	cfg, _ := execConfig(t, m)
	cfg.Engine.Tools = append(cfg.Engine.Tools, lookup)
	cfg.Lookup = func(name string) models.Info {
		info := models.Info{Slug: name, ShellType: models.ShellUnifiedExec}
		if name == "no-shell" {
			info.ShellType = models.ShellDisabled
		}
		return info
	}
	cfg.Engine.ModelName = "no-shell"
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	next(t, s)
	start, err := s.StartTurn(t.Context(), "跑一下")
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)
	luna := "gpt-6-luna"
	start, err = s.StartTurnWith(t.Context(), "现在呢", SettingsUpdate{Model: &luna})
	if err != nil {
		t.Fatal(err)
	}
	complete(t, s, start.TurnID)

	names := func(p int) (out []string) {
		for _, tool := range m.Prompts()[p].Tools {
			out = append(out, tool.Name)
		}
		return out
	}
	if got := names(0); !slices.Equal(got, []string{"lookup"}) {
		t.Errorf("no-shell is sent %v, want lookup alone", got)
	}
	if got := names(2); !slices.Equal(got, []string{"exec_command", "write_stdin", "lookup"}) {
		t.Errorf("gpt-6-luna is sent %v", got)
	}
	var out string
	for _, it := range m.Prompts()[1].Input {
		if it.Type == "function_call_output" {
			out = it.Output
		}
	}
	if out != "error: unknown tool exec_command" {
		t.Errorf("the call's answer %q", out)
	}
}

// TestNoTTY: with NoTTY the model is sent an exec_command without the tty
// parameter, nor a word of it, by a session with a catalog or without,
// and a call that asks for a terminal is refused, unrun. The Config, which
// other sessions share, keeps its tools. Codex's
// exec_command_hides_and_rejects_tty_when_disabled.
func TestNoTTY(t *testing.T) {
	for name, lookup := range map[string]func(string) models.Info{
		"no catalog": nil,
		"a catalog": func(name string) models.Info {
			return models.Info{Slug: name, ShellType: models.ShellUnifiedExec}
		},
	} {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t,
				modeltest.Calls(modeltest.Call("call_1", "exec_command", `{"cmd":"echo $$ > pid","tty":true}`)),
				modeltest.Answer("不能用终端。"))
			cfg, dir := execConfig(t, m)
			cfg.Lookup = lookup
			cfg.NoTTY = true
			s := Start(t.Context(), cfg)
			defer shutdown(s)
			next(t, s)
			start, err := s.StartTurn(t.Context(), "开个终端")
			if err != nil {
				t.Fatal(err)
			}
			complete(t, s, start.TurnID)
			sent := m.Prompts()[0].Tools[0]
			if sent.Name != "exec_command" || strings.Contains(string(sent.Parameters), "tty") || strings.Contains(sent.Description, "PTY") {
				t.Errorf("the model is sent %s: %q %s", sent.Name, sent.Description, sent.Parameters)
			}
			if !strings.Contains(string(cfg.Engine.Tools[0].Parameters), `"tty"`) {
				t.Error("the Config's own tools changed")
			}
			in := m.Prompts()[1].Input
			if out := in[len(in)-1].Output; out != "error: TTY execution is disabled by config; omit `tty` or set it to false." {
				t.Errorf("the call's answer %q", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "pid")); err == nil {
				t.Error("the command ran")
			}
		})
	}
}
