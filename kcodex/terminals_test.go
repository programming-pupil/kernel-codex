//go:build unix

package kcodex_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestAgentBackgroundTerminals, at both layers: a command the model
// starts runs on past its call and its turn; the program lists it and
// stops it. Lesson 50.
func TestAgentBackgroundTerminals(t *testing.T) {
	for _, l := range kcodextest.Layers {
		dir := t.TempDir()
		args, _ := json.Marshal(map[string]any{"cmd": "echo $$ > pid; sleep 30", "workdir": dir, "yield_time_ms": 250})
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l,
			Config: kcodex.Config{BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}}},
			modeltest.Calls(modeltest.Call("c1", "exec_command", string(args))),
			modeltest.Answer("在后台跑着，会话 1000。"))
		if _, err := h.Run("后台跑个任务"); err != nil {
			t.Fatal(err)
		}
		want := []kcodex.BackgroundTerminal{{ID: 1000, Command: "echo $$ > pid; sleep 30", Running: true}}
		if got := h.Session.BackgroundTerminals(); !slices.Equal(got, want) {
			t.Fatalf("%s: BackgroundTerminals = %v, want %v", l, got, want)
		}
		data, _ := os.ReadFile(filepath.Join(dir, "pid"))
		pgid, err := strconv.Atoi(strings.TrimSpace(string(data)))
		if err != nil || syscall.Kill(-pgid, 0) != nil {
			t.Fatalf("%s: the command is not running (%q)", l, data)
		}
		if err := h.Session.CleanBackgroundTerminals(t.Context()); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second) // the group's last ones reaped by init
		for syscall.Kill(-pgid, 0) == nil && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if syscall.Kill(-pgid, 0) == nil || len(h.Session.BackgroundTerminals()) != 0 {
			t.Errorf("%s: still running after CleanBackgroundTerminals", l)
		}
	}
}

// TestUnifiedExecTTY: the feature unified_exec_tty decides whether the
// model is offered a terminal; a Refresh changes that from the next turn
// on (Lesson 23). Lesson 51.
func TestUnifiedExecTTY(t *testing.T) {
	for _, l := range kcodextest.Layers {
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l,
			Config: kcodex.Config{BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand(), kcodex.WriteStdin()}}},
			modeltest.Answer("有。"), modeltest.Answer("没有。"))
		if _, err := h.Run("有终端吗？"); err != nil {
			t.Fatal(err)
		}
		if err := h.Session.Refresh(func() (map[string]bool, error) {
			return map[string]bool{"unified_exec_tty": false}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Run("现在呢？"); err != nil {
			t.Fatal(err)
		}
		for i, want := range []bool{true, false} {
			body, err := json.Marshal(h.Prompts()[i].Tools)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(body), "tty"); got != want {
				t.Errorf("%s: request %d offers a terminal: %t, want %t", l, i+1, got, want)
			}
		}
	}
}
