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

// TestExecShell: kcodex exec runs the model's commands in $SHELL, a login
// shell, but not with allow_login_shell off. Lesson 54.
func TestExecShell(t *testing.T) {
	bash := shelltest.Need(t, usershell.Bash)
	for _, tt := range []struct {
		name, config, want string
	}{
		{"nothing said", "", "login 1"},
		{"no login shell", "allow_login_shell = false\n", "login 0"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			home := shelltest.Home(t, map[string]string{".bash_profile": "export DEMO_LOGIN=1\n"})
			t.Setenv("HOME", home)
			t.Setenv("ZDOTDIR", home)
			t.Setenv("SHELL", bash.Path)
			shelltest.Guard(t, os.Environ())
			call := func(id, cmd string) modeltest.Reply {
				args, err := json.Marshal(map[string]string{"cmd": cmd})
				if err != nil {
					t.Fatal(err)
				}
				return modeltest.Calls(modeltest.Call(id, "exec_command", string(args)))
			}
			m := modeltest.New(t, call("call_1", `echo "login ${DEMO_LOGIN-0}"`), modeltest.Answer("好。"))
			useModel(t, m)
			workDir(t)
			configHome(t, tt.config, "")
			code, _, stderr := runKcodex(t, "exec", "-yolo", "打个招呼")
			if code != 0 {
				t.Fatalf("exit code %d, stderr:\n%s", code, stderr)
			}
			var got string
			for _, it := range m.Prompts()[1].Input {
				if it.Type == "function_call_output" {
					got = it.Output
				}
			}
			if !strings.HasSuffix(got, "Output:\n"+tt.want+"\n") {
				t.Errorf("got %q, want it to end with %q", got, tt.want)
			}
		})
	}
}
