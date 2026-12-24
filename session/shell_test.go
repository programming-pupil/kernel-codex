//go:build unix

package session

import (
	"encoding/json"
	"strings"
	"testing"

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
	return cfg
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

// TestShellLogin: a command runs in a login
// shell, which has not read ~/.bashrc; with none of these allowed, in one
// that has read nothing, and a call that asks for one is refused. The
// user's command runs in one all the same.
func TestShellLogin(t *testing.T) {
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
		cfg.NoLoginShell = tt.no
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

// TestShellZero: a program that names no shell has none of this: its
// commands run with /bin/sh -c, and the model is offered neither shell nor
// login.
func TestShellZero(t *testing.T) {
	m, answers := ran(t, map[string]any{"cmd": `echo "$0 ${DEMO_LOGIN-0}"`})
	home := shelltest.Home(t, map[string]string{".profile": "export DEMO_LOGIN=1\n"})
	cfg, _ := execConfig(t, m)
	cfg.CommandEnv = shellenv.Env{Base: shelltest.Env(t, home)}
	s := Start(t.Context(), cfg)
	defer shutdown(s)
	turn(t, s, "看看")
	if got := answers(s); len(got) != 1 || got[0] != "/bin/sh 0\n" {
		t.Errorf("got %q", got)
	}
	if p := string(m.Prompts()[0].Tools[0].Parameters); strings.Contains(p, `"login"`) || strings.Contains(p, `"shell"`) {
		t.Errorf("offered: %s", p)
	}
}
