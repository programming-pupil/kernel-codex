package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// The commands of these tests run in a shell of the test's too, with
// startup files of its own: sh, in testHome, where there are none. init
// runs in a process a test started as well, which keeps what it was
// given. Lesson 54.
func init() {
	if os.Getenv("KCODEX_TEST_MAIN") == "1" {
		return
	}
	home := filepath.Join(os.TempDir(), "kcodex-no-startup-files") // never made: nothing to read
	for name, value := range map[string]string{"HOME": home, "ZDOTDIR": home, "SHELL": "/bin/sh"} {
		if err := os.Setenv(name, value); err != nil {
			panic(err)
		}
	}
}

// TestExecShell: kcodex exec runs the model's commands in $SHELL, with
// what its startup files set up; an admin's allow_login_shell, or the
// user's, keeps them out. A command waits for the snapshot's file to be
// there: the model of the test answers at once, as no real one does.
// Lesson 54.
func TestExecShell(t *testing.T) {
	bash := shelltest.Need(t, usershell.Bash)
	const wait = `for i in $(seq 1000); do ls "$KCODEX_HOME"/shell_snapshots/*.sh >/dev/null 2>&1 && break; sleep 0.01; done`
	for _, tt := range []struct {
		name, config string
		first        string // the first command
		want         string
	}{
		{"snapshot", "", wait, "alias says hi, login 1"},
		{"snapshot off", "[features]\nshell_snapshot = false\n", "true", "no alias, login 1"},
		{"no login shell", "allow_login_shell = false\n", "true", "no alias, login 0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := shelltest.Home(t, map[string]string{
				".bash_profile": "export DEMO_LOGIN=1\n",
				".bashrc":       "alias hi='echo alias says hi, login'\n",
			})
			t.Setenv("HOME", home)
			t.Setenv("ZDOTDIR", home)
			t.Setenv("SHELL", bash.Path)
			shelltest.Guard(t, os.Environ())
			second := `hi ${DEMO_LOGIN-0} 2>/dev/null || echo "no alias, login ${DEMO_LOGIN-0}"`
			call := func(id, cmd string) modeltest.Reply {
				args, err := json.Marshal(map[string]string{"cmd": cmd})
				if err != nil {
					t.Fatal(err)
				}
				return modeltest.Calls(modeltest.Call(id, "exec_command", string(args)))
			}
			m := modeltest.New(t, call("call_1", tt.first), call("call_2", second), modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			configHome(t, tt.config, "")
			code, _, stderr := runKcodex(t, "exec", "-yolo", "打个招呼")
			if code != 0 {
				t.Fatalf("exit code %d, stderr:\n%s", code, stderr)
			}
			var got string
			for _, it := range m.Prompts()[2].Input {
				if it.Type == "function_call_output" {
					got = it.Output
				}
			}
			if !strings.HasSuffix(got, "Output:\n"+tt.want+"\n") {
				t.Errorf("got %q, want it to end with %q", got, tt.want)
			}
			files, err := filepath.Glob(filepath.Join(os.Getenv("KCODEX_HOME"), "shell_snapshots", "*"))
			if err != nil || len(files) != 0 {
				t.Errorf("left: %q, %v", files, err)
			}
		})
	}
}
