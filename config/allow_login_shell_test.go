package config

import (
	"strings"
	"testing"
)

// TestAllowLoginShell: allow_login_shell is read from the layers, and an
// admin's requirement wins, with a word to a user who said otherwise.
// Lesson 54.
func TestAllowLoginShell(t *testing.T) {
	yes, no := true, false
	for _, tt := range []struct {
		name, user, required string
		want                 *bool
		warning              string
	}{
		{"not set", "", "", nil, ""},
		{"off", "allow_login_shell = false\n", "", &no, ""},
		{"required off", "", "allow_login_shell = false\n", &no, ""},
		{"required off, set on", "allow_login_shell = true\n", "allow_login_shell = false\n", &no, "allow_login_shell = true (user"},
		{"required on, set off", "allow_login_shell = false\n", "allow_login_shell = true\n", &yes, "allow_login_shell = false (user"},
		{"the same", "allow_login_shell = false\n", "allow_login_shell = false\n", &no, ""},
	} {
		v, warnings := enforce(t, adminHome(t, tt.user, tt.required))
		if got := v.AllowLoginShell; (got == nil) != (tt.want == nil) || got != nil && *got != *tt.want {
			t.Errorf("%s: %v", tt.name, got)
		}
		if text := strings.Join(warnings, "\n"); (text == "") != (tt.warning == "") || !strings.HasPrefix(text, tt.warning) {
			t.Errorf("%s: warnings %q", tt.name, text)
		}
	}
}
