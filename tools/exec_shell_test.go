package tools_test

import (
	"encoding/json"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// TestOfferShell: the model is offered shell and login, in Codex's words,
// where the commands run in the user's shell; not login where no command
// may run in a login shell. Lesson 54.
func TestOfferShell(t *testing.T) {
	const (
		shell = "Shell binary to launch. Defaults to the user's default shell."
		login = "Request login-shell startup. Omit to inherit."
	)
	zsh := usershell.Shell{Kind: usershell.Zsh, Path: "/bin/zsh"}
	for _, tt := range []struct {
		name         string
		c            usershell.Commands
		noTTY        bool
		shell, login string
	}{
		{"no shell", usershell.Commands{}, false, "", ""},
		{"zsh", usershell.Commands{User: zsh}, false, shell, login},
		{"zsh, no terminal", usershell.Commands{User: zsh}, true, shell, login},
		{"zsh, no login", usershell.Commands{User: zsh, NoLogin: true}, false, shell, ""},
	} {
		var p struct {
			Properties map[string]struct{ Type, Description string }
			Required   []string
		}
		if err := json.Unmarshal(tools.Offer(tools.ExecCommand().Spec(), tt.noTTY, tt.c).Parameters, &p); err != nil {
			t.Fatal(tt.name, err)
		}
		if got := p.Properties["shell"].Description; got != tt.shell {
			t.Errorf("%s: shell: %q", tt.name, got)
		}
		if got := p.Properties["login"]; got.Description != tt.login || tt.login != "" && got.Type != "boolean" {
			t.Errorf("%s: login: %+v", tt.name, got)
		}
		if _, ok := p.Properties["tty"]; ok == tt.noTTY {
			t.Errorf("%s: tty offered: %v", tt.name, ok)
		}
		if len(p.Required) != 1 || p.Required[0] != "cmd" {
			t.Errorf("%s: required %q", tt.name, p.Required)
		}
	}
	other := tools.WriteStdin().Spec()
	if got := tools.Offer(other, true, usershell.Commands{User: zsh}); string(got.Parameters) != string(other.Parameters) {
		t.Error("write_stdin changed")
	}
}
