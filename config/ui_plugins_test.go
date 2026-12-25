package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/pluginhost"
)

// TestUIPlugins: [ui_plugins.<name>], by name. Lesson 75.
func TestUIPlugins(t *testing.T) {
	o := adminHome(t, "[ui_plugins.git]\ncommand = \"/usr/bin/git-line\"\n[ui_plugins.cost]\ncommand = \"/usr/bin/env\"\nargs = [\"A=b\", \"cost\"]\n", "")
	v, warnings := enforce(t, o)
	want := []pluginhost.Plugin{{Name: "cost", Command: "/usr/bin/env", Args: []string{"A=b", "cost"}}, {Name: "git", Command: "/usr/bin/git-line"}}
	if got := v.Plugins(); !reflect.DeepEqual(got, want) || len(warnings) > 0 {
		t.Errorf("%+v, warnings %q", got, warnings)
	}
}

// TestUIPluginsWrong: one that cannot be started, or named, is an error,
// whether or not the feature is on.
func TestUIPluginsWrong(t *testing.T) {
	many := ""
	for i := range 9 {
		many += fmt.Sprintf("[ui_plugins.p%d]\ncommand = \"/x\"\n", i)
	}
	for user, want := range map[string]string{
		"[ui_plugins.git]\ncommand = \"git-line\"\n":      `ui_plugins.git.command = "git-line" (user `,
		"[ui_plugins.git]\ncommand = \"~/git-line\"\n":    "want an absolute path",
		"[ui_plugins.git]\nargs = [\"x\"]\n":              "ui_plugins.git.command is not set",
		"[ui_plugins.\"a b\"]\ncommand = \"/x\"\n":        `ui_plugins: "a b"`,
		"[ui_plugins.\"\\u001b[2J\"]\ncommand = \"/x\"\n": `ui_plugins: "\x1b[2J"`,
		many: "ui_plugins: 9 of them, and there may be 8",
	} {
		s, err := Load(adminHome(t, user, ""))
		if err == nil {
			_, _, err = s.Enforce()
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want an error with %s", user, err, want)
		}
	}
}
