//go:build unix

package kcodex_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 83: what the model is told of the commands it left running. They are
// real processes, each with a time limit of its own, and end when the test
// says so: untilFile waits for a file. Ctrl+C ends it too, whenever it comes: without the
// trap bash goes on if a sleep was just over, about one time in 12.

const untilFile = `trap 'exit 130' INT; i=0; while [ ! -e done ] && [ $i -lt 1500 ]; do i=$((i+1)); sleep 0.02; done; echo ok`

// startsOne is a reply that starts one, in dir, and waits a quarter of a
// second for it.
func startsOne(id, dir string) modeltest.Reply {
	args, _ := json.Marshal(map[string]any{"cmd": untilFile, "workdir": dir, "yield_time_ms": 250})
	return modeltest.Calls(modeltest.Call(id, "exec_command", string(args)))
}

// ends has the commands in dir come to their end, and waits till s has seen
// it.
func ends(t *testing.T, s *kcodex.Session, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "done"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if !slices.ContainsFunc(s.BackgroundTerminals(), func(b kcodex.BackgroundTerminal) bool { return b.Running }) {
			return
		}
	}
	t.Fatal("the command does not end")
}

// shellConfig is a config whose model runs commands and is told of nothing but
// those.
func shellConfig(m kcodex.Model) kcodex.Config {
	return kcodex.Config{Model: m, ModelName: "gpt-6-luna", Store: threadstore.NewMemory(nil),
		BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}}
}

// toldCommands is what the request n, from 1, says of the commands: what comes
// after the first line, each time.
func toldCommands(m *modeltest.Model, n int) []string {
	var out []string
	for s := range fragment.Said(m.Prompts()[n-1].Input, fragment.CommandSessions) {
		_, list, _ := strings.Cut(s, "results for write_stdin.\n")
		out = append(out, strings.TrimSpace(list))
	}
	return out
}

func checkCommands(t *testing.T, m *modeltest.Model, n int, when string, want ...string) {
	t.Helper()
	if got := toldCommands(m, n); !slices.Equal(got, want) {
		t.Errorf("request %d, %s: told %q, want %q", n, when, got, want)
	}
}

const (
	itRuns   = "1000: running"
	itExited = "1000: exited; poll to collect"
	itIsGone = "None."
)

// TestCommandsSaid: a command left running is told as it is before each
// request, if that is news: it runs; it exited, while nobody asked; it is
// collected.
func TestCommandsSaid(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t,
		startsOne("c1", dir), modeltest.Answer("在跑。"),
		modeltest.Answer("还在跑。"),
		modeltest.Calls(modeltest.Call("c2", "write_stdin", `{"session_id":1000}`)), modeltest.Answer("过了。"),
		modeltest.Answer("好。"))
	a, err := kcodex.New(shellConfig(m))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })

	say(t, s, "跑一下测试")
	checkCommands(t, m, 1, "before there was any")
	checkCommands(t, m, 2, "one runs on", itRuns)
	say(t, s, "先不管它")
	checkCommands(t, m, 3, "it still runs", itRuns)
	ends(t, s, dir)
	say(t, s, "结果呢")
	checkCommands(t, m, 4, "it exited meanwhile", itRuns, itExited)
	in := m.Prompts()[3].Input
	if in[len(in)-1].Content[0].Text != "结果呢" {
		t.Errorf("it is told after the user's words: %+v", in[len(in)-1])
	}
	checkCommands(t, m, 5, "it is collected", itRuns, itExited, itIsGone)
	say(t, s, "谢谢")
	checkCommands(t, m, 6, "nothing changed", itRuns, itExited, itIsGone)
}

// TestCommandsSaidMidTurn: one that exits while the turn is busy with something
// else is told of with the turn's next request.
func TestCommandsSaidMidTurn(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t, startsOne("c1", dir),
		modeltest.Calls(modeltest.Call("c2", "look", `{}`)), modeltest.Answer("过了。"))
	cfg := shellConfig(m)
	var s *kcodex.Session
	type args struct{}
	cfg.Tools = append(cfg.Tools, kcodex.NewTool(kcodex.ToolSpec{Name: "look", Description: "Looks at the page."}, func(context.Context, args) (string, error) {
		ends(t, s, dir)
		return "标题没变", nil
	}))
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s = a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "跑一下测试，再看看首页")
	checkCommands(t, m, 2, "one runs on", itRuns)
	checkCommands(t, m, 3, "it exited while the page was looked at", itRuns, itExited)
}

// TestCommandsNotHanded: a script waits for a command while the model does
// something else. The command is the script's as long as its first call waits:
// the model is not told its number, and does not read away what the script waits
// for.
func TestCommandsNotHanded(t *testing.T) {
	dir := t.TempDir()
	cmd, _ := json.Marshal(map[string]any{"cmd": "touch up; " + untilFile, "workdir": dir, "yield_time_ms": 30_000})
	m := modeltest.New(t,
		modeltest.Calls(script("a", `const w = tools.exec_command(`+string(cmd)+`); await tools.look({}); text("begun"); yield_control(); text((await w).output)`)),
		modeltest.Calls(modeltest.Call("b", "wait", `{"cell_id":"1","yield_time_ms":60000}`)), modeltest.Answer("过了。"))
	cfg := shellConfig(m)
	var s *kcodex.Session
	type args struct{}
	look := kcodex.Parallel(kcodex.NewTool(kcodex.ToolSpec{Name: "look", Description: "Waits till the command runs."}, func(ctx context.Context, _ args) (string, error) {
		for len(s.BackgroundTerminals()) == 0 {
			if ctx.Err() != nil {
				return "", ctx.Err()
			}
			time.Sleep(10 * time.Millisecond)
		}
		return "it runs", nil
	}))
	cfg.Tools = append(cfg.Tools, look, kcodex.CodeMode(), kcodex.CodeModeWait())
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s = a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	ran := make(chan error, 1)
	go func() {
		_, err := s.Run(t.Context(), "跑一下测试", nil)
		ran <- err
	}()
	for deadline := time.Now().Add(time.Minute); len(m.Prompts()) < 2; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no second request")
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "done"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-ran; err != nil {
		t.Fatal(err)
	}
	checkCommands(t, m, 2, "a script waits for it")
	checkCommands(t, m, 3, "the script has it")
}

// TestCommandsNotSaid: with the feature off, nothing; and to a model that has
// nothing to read their output with, that it does not.
func TestCommandsNotSaid(t *testing.T) {
	for _, tt := range []struct {
		name string
		with func(*kcodex.Config)
		want []string
	}{
		{"off", func(c *kcodex.Config) { c.Features = map[string]bool{"command_sessions_world_state": false} }, nil},
		{"no write_stdin", func(c *kcodex.Config) { c.Tools = c.Tools[:1] },
			[]string{"write_stdin is unavailable with the current tool set.\n" + itRuns}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, startsOne("c1", t.TempDir()), modeltest.Answer("在跑。"))
			cfg := shellConfig(m)
			tt.with(&cfg)
			a, err := kcodex.New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			t.Cleanup(func() { _ = s.Close() })
			say(t, s, "跑一下测试")
			checkCommands(t, m, 2, "one runs on", tt.want...)
		})
	}
}

// TestCommandsAfterwards: the commands are the process's, and the history goes
// on without it. A session resumed, forked or taken back has none, and says so
// if the history it goes on from speaks of one; the next to be started has the
// number of the first again.
func TestCommandsAfterwards(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t, startsOne("c1", dir), modeltest.Answer("在跑。"),
		modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"), modeltest.Answer("好。"),
		startsOne("c2", dir), modeltest.Answer("又起了一个。"), modeltest.Answer("好。"), modeltest.Answer("好。"))
	cfg := shellConfig(m)
	var s *kcodex.Session
	next := func(open func(a *kcodex.Agent) (*kcodex.Session, error)) {
		t.Helper()
		a, err := kcodex.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := open(a)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = opened.Close() })
		s = opened
	}
	closeIt := func(s *kcodex.Session) {
		t.Helper()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
	resume := func(id string) {
		t.Helper()
		next(func(a *kcodex.Agent) (*kcodex.Session, error) { return a.ResumeID(t.Context(), id) })
	}

	next(func(a *kcodex.Agent) (*kcodex.Session, error) { return a.Start(t.Context()), nil })
	say(t, s, "起开发服务器")
	checkCommands(t, m, 2, "started", itRuns)
	first := s
	next(func(a *kcodex.Agent) (*kcodex.Session, error) {
		return a.Fork(t.Context(), first.ID(), kcodex.ForkParams{})
	})
	say(t, s, "换个写法")
	checkCommands(t, m, 3, "forked, while the first runs on", itRuns, itIsGone)
	closeIt(s)
	closeIt(first)

	next(func(a *kcodex.Agent) (*kcodex.Session, error) {
		return a.Rollback(t.Context(), first.ID(), kcodex.RollbackParams{Turns: 1})
	})
	say(t, s, "不起了")
	checkCommands(t, m, 4, "taken back to before it was started")
	closeIt(s)
	resume(s.ID())
	say(t, s, "接着来")
	checkCommands(t, m, 5, "resumed, and there never was one")
	say(t, s, "再来")
	checkCommands(t, m, 6, "there never was one")

	say(t, s, "还是起一个")
	checkCommands(t, m, 8, "started", itRuns)
	closeIt(s)
	resume(s.ID())
	say(t, s, "接着来")
	checkCommands(t, m, 9, "resumed, and it is gone", itRuns, itIsGone)
	say(t, s, "再来")
	checkCommands(t, m, 10, "it was told so", itRuns, itIsGone)
}

// TestCommandsNumberedAnew: the first command of the process that goes on is
// 1000 again. That it runs is news, though the model was told the same of
// another.
func TestCommandsNumberedAnew(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t, startsOne("c1", dir), modeltest.Answer("在跑。"), startsOne("c2", dir), modeltest.Answer("又起了。"))
	cfg := shellConfig(m)
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "起开发服务器")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "再起一次")
	checkCommands(t, m, 4, "started anew", itRuns, itIsGone, itRuns)
}

// TestCommandsHeard: a session written by a kcodex that did not tell the model of
// its commands. The answer to the model's call did, so it is told that there are
// none.
func TestCommandsHeard(t *testing.T) {
	m := modeltest.New(t, startsOne("c1", t.TempDir()), modeltest.Answer("在跑。"), modeltest.Answer("好。"))
	cfg := shellConfig(m)
	cfg.Features = map[string]bool{"command_sessions_world_state": false}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "起开发服务器")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Features = nil
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	if s, err = a.ResumeID(t.Context(), s.ID()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	say(t, s, "接着来")
	checkCommands(t, m, 3, "resumed", itIsGone)
}

// TestCommandsSuspended: a turn suspended goes on in a process that does not
// have its commands.
func TestCommandsSuspended(t *testing.T) {
	g := modeltest.NewGate()
	m := modeltest.New(t, startsOne("c1", t.TempDir()), modeltest.Answer("在跑。").Hold(0, g), modeltest.Answer("得重跑。"))
	suspended(t, shellConfig(m), g, func(*kcodex.Config) {}, kcodex.Input{kcodex.InputText("跑一下测试")})
	checkCommands(t, m, 2, "one runs on", itRuns)
	checkCommands(t, m, 3, "gone on with, in another process", itRuns, itIsGone)
}

// TestCommandsStopped: the user stops the turn while the command's first call
// waits, and has kcodex stop the command later on.
func TestCommandsStopped(t *testing.T) {
	dir := t.TempDir()
	args, _ := json.Marshal(map[string]any{"cmd": "touch up; " + untilFile, "workdir": dir, "yield_time_ms": 30_000})
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "exec_command", string(args))), modeltest.Answer("我去收。"), modeltest.Answer("好。"))
	a, err := kcodex.New(shellConfig(m))
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	t.Cleanup(func() { _ = s.Close() })
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(dir, "up")); err == nil {
				stop()
			}
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, err := s.Run(ctx, "跑一下测试", nil); err == nil {
		t.Fatal("the turn was not stopped")
	}
	say(t, s, "手滑按停了，继续")
	checkCommands(t, m, 2, "the turn was stopped, the command runs on", itRuns)
	if err := s.CleanBackgroundTerminals(t.Context()); err != nil {
		t.Fatal(err)
	}
	say(t, s, "算了，停掉了")
	checkCommands(t, m, 3, "the user stopped it", itRuns, itIsGone)
}
