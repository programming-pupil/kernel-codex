package usershell

import (
	"slices"
	"testing"
)

func TestKindOf(t *testing.T) {
	for path, want := range map[string]Kind{
		"/bin/zsh": Zsh, "bash": Bash, "/opt/homebrew/bin/bash": Bash, "/bin/sh": Sh,
		"/usr/bin/fish": "", "/usr/local/bin/pwsh": "", "": "", "/bin/zsh/": Zsh,
	} {
		if got := KindOf(path); got != want {
			t.Errorf("KindOf(%q) = %q, want %q", path, got, want)
		}
	}
}

func TestUser(t *testing.T) {
	mac, linux := []Kind{Zsh, Bash}, []Kind{Bash, Zsh}
	for _, tt := range []struct {
		name, path string
		usual      []Kind
		there      []string
		want       Shell
	}{
		{"the user's", "/opt/homebrew/bin/bash", mac, []string{"/opt/homebrew/bin/bash", "/bin/zsh"}, Shell{Bash, "/opt/homebrew/bin/bash"}},
		{"not there any more", "/opt/homebrew/bin/bash", mac, []string{"/bin/zsh", "/bin/bash"}, Shell{Zsh, "/bin/zsh"}},
		{"fish, on macOS", "/usr/bin/fish", mac, []string{"/usr/bin/fish", "/bin/zsh", "/bin/bash"}, Shell{Zsh, "/bin/zsh"}},
		{"fish, on Linux", "/usr/bin/fish", linux, []string{"/usr/bin/fish", "/usr/bin/zsh", "/usr/bin/bash"}, Shell{Bash, "/usr/bin/bash"}},
		{"nobody said", "", linux, []string{"/usr/bin/zsh"}, Shell{Zsh, "/usr/bin/zsh"}},
		{"none", "", linux, nil, Shell{Sh, "/bin/sh"}},
	} {
		got := user(tt.path, tt.usual, places, func(p string) bool { return slices.Contains(tt.there, p) })
		if got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// TestNamed: a call names a kind of shell, not a program to run.
func TestNamed(t *testing.T) {
	mine := Shell{Zsh, "/home/me/bin/zsh"}
	for name, want := range map[string]Shell{
		"zsh": mine, "/bin/zsh": mine, "/tmp/evil/zsh": mine,
		"sh": {Sh, "/bin/sh"}, "/tmp/evil/sh": {Sh, "/bin/sh"},
		"fish": {Sh, "/bin/sh"}, "/tmp/evil/tool": {Sh, "/bin/sh"},
	} {
		if got := mine.Named(name); got != want {
			t.Errorf("Named(%q) = %+v, want %+v", name, got, want)
		}
	}
}

func TestArgs(t *testing.T) {
	for _, tt := range []struct {
		s     Shell
		login bool
		want  []string
	}{
		{Shell{}, false, []string{"/bin/sh", "-c", "ls"}},
		{Shell{}, true, []string{"/bin/sh", "-lc", "ls"}},
		{Shell{Zsh, "/bin/zsh"}, true, []string{"/bin/zsh", "-lc", "ls"}},
		{Shell{Zsh, "/bin/zsh"}, false, []string{"/bin/zsh", "-c", "ls"}},
	} {
		if got := tt.s.Args("ls", tt.login); !slices.Equal(got, tt.want) {
			t.Errorf("%+v, login %v: %q", tt.s, tt.login, got)
		}
	}
}
