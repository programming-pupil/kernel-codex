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
// says so: untilFile waits for a file.

const untilFile = `i=0; while [ ! -e done ] && [ $i -lt 1500 ]; do i=$((i+1)); sleep 0.02; done; echo ok`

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
		Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}}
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
