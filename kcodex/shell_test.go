//go:build unix

package kcodex_test

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// TestShellSnapshot, at both layers: with Config.Shell and SnapshotDir, a
// command has the user's alias; the feature shell_snapshot turned off
// (Session.Refresh), it runs in a login shell from the next turn on, which
// does not know it. Lesson 54.
func TestShellSnapshot(t *testing.T) {
	bash := shelltest.Need(t, usershell.Bash)
	for _, l := range kcodextest.Layers {
		env := shelltest.Env(t, shelltest.Home(t, map[string]string{".bashrc": "alias hi='echo alias says hi'\n"}))
		dir := t.TempDir()
		args, _ := json.Marshal(map[string]string{"cmd": "hi 2>/dev/null || echo no alias", "workdir": dir})
		call := func(id string) modeltest.Reply {
			return modeltest.Calls(modeltest.Call(id, "exec_command", string(args)))
		}
		h := kcodextest.NewWith(t, kcodextest.Options{Layer: l, Config: kcodex.Config{
			BypassApprovals: true, Tools: []kcodex.Tool{kcodex.ExecCommand()}, Cwd: dir,
			Shell: bash, SnapshotDir: filepath.Join(dir, "shell_snapshots"), CommandEnv: kcodex.CommandEnv{Base: env}}},
			call("c1"), modeltest.Answer("有。"), call("c2"), modeltest.Answer("没有。"))
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
			if files, _ := filepath.Glob(filepath.Join(dir, "shell_snapshots", "*.sh")); len(files) == 1 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s: no snapshot", l)
			}
		}
		if _, err := h.Run("打个招呼"); err != nil {
			t.Fatal(err)
		}
		if err := h.Session.Refresh(func() (map[string]bool, error) {
			return map[string]bool{"shell_snapshot": false}, nil
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := h.Run("再来一次"); err != nil {
			t.Fatal(err)
		}
		var got []string
		prompts := h.Prompts()
		for _, it := range prompts[len(prompts)-1].Input {
			if it.Type == "function_call_output" {
				_, out, _ := strings.Cut(it.Output, "Output:\n")
				got = append(got, out)
			}
		}
		if want := []string{"alias says hi\n", "no alias\n"}; !slices.Equal(got, want) {
			t.Errorf("%s: %q, want %q", l, got, want)
		}
	}
}
