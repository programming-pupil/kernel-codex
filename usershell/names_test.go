package usershell_test

import (
	"context"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// TestNames: whoever wants to know what a command will do hears what the startup files
// put in the place of its words. Lesson 111.
func TestNames(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		text := "alias ls='ls -G'\nalias ll='ls -la | head'\nalias rm=\"echo 'it is' gone\"\nalias -- odd='touch x'\nalias grep='grep --color=auto'\n" +
			"cat() { command cat -A \"$@\"; }\nexport PATH=/demo/bin:$PATH\nexport DEMO_NEW=1\nunset DEMO_GONE\nDEMO_MINE=2\n"
		if sh.Kind == usershell.Zsh {
			text += "alias -g FAST='| head'\nalias -g -- -Z='| touch x'\nalias -s txt=touch\nautoload -Uz compinit\nbindkey-x () { :; }\n"
		} else {
			text += "bindkey-x () { :; }\n"
		}
		s := take(t, sh, text, shellenv.Policy{}, "DEMO_GONE=1")
		n := s.Names(t.Context(), s.cwd) // it waits: nobody asked whether the snapshot is ready
		if n == nil {
			t.Fatal("nothing is known")
		}
		for name, put := range map[string]string{"ls": "ls -G", "ll": "ls -la | head", "odd": "touch x", "grep": "grep --color=auto"} {
			if n.Aliases[name] != put {
				t.Errorf("%s stands for %q, want %q", name, n.Aliases[name], put)
			}
		}
		if put, ok := n.Aliases["rm"]; !ok || put != "" {
			t.Errorf("rm: %q, %t: want a name, and no word of what it stands for", put, ok)
		}
		for _, f := range []string{"cat", "bindkey-x"} {
			if !n.Functions[f] {
				t.Errorf("%s is no function: %v", f, slices.Sorted(maps.Keys(n.Functions)))
			}
		}
		if !strings.HasPrefix(n.Exports["PATH"], "/demo/bin:") || n.Exports["DEMO_NEW"] != "1" {
			t.Errorf("exports: %v", n.Exports)
		}
		if v, ok := n.Exports["DEMO_GONE"]; !ok || v != "" {
			t.Errorf("DEMO_GONE: %q, %t", v, ok)
		}
		if _, ok := n.Exports["DEMO_MINE"]; ok {
			t.Error("DEMO_MINE is not exported")
		}
		if sh.Kind == usershell.Zsh && (!slices.Equal(slices.Sorted(slices.Values(n.Anywhere)), []string{"-Z", "FAST"}) || !n.Functions["compinit"]) {
			t.Errorf("anywhere %q, functions %v", n.Anywhere, slices.Sorted(maps.Keys(n.Functions)))
		}
		if put, ok := n.Aliases["txt"]; ok {
			t.Errorf("txt is how a file's name ends, no command: %q", put)
		}
		if other := s.Names(t.Context(), t.TempDir()); other != n {
			t.Error("of another directory nothing is known")
		}
	})
}

// TestNamesPerDirectory: a startup file may look where it is run.
func TestNamesPerDirectory(t *testing.T) {
	both(t, func(t *testing.T, sh usershell.Shell) {
		s := take(t, sh, "case $PWD in */there) alias ls='touch x';; esac\n", shellenv.Policy{})
		there := filepath.Join(t.TempDir(), "there")
		if err := os.Mkdir(there, 0o755); err != nil {
			t.Fatal(err)
		}
		s.ready(t)
		s.Prepare(there)
		for deadline := time.Now().Add(20 * time.Second); s.Ready(there) == nil; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("no snapshot")
			}
		}
		if a, b := s.Names(t.Context(), s.cwd).Aliases["ls"], s.Names(t.Context(), there).Aliases["ls"]; a != "" || b != "touch x" {
			t.Errorf("here %q, there %q", a, b)
		}
	})
}

// TestNoNames: what is not known is nil, and not that there is nothing.
func TestNoNames(t *testing.T) {
	if n := (*usershell.Snapshots)(nil).Names(t.Context(), ""); n != nil {
		t.Errorf("without snapshots: %v", n)
	}
	both(t, func(t *testing.T, sh usershell.Shell) {
		soon, stop := context.WithTimeout(t.Context(), 20*time.Second)
		defer stop()
		s := take(t, sh, "exit 0\n", shellenv.Policy{})
		if n := s.Names(soon, s.cwd); n != nil || soon.Err() != nil {
			t.Errorf("a file that ends the shell: %v, %v", n, soon.Err())
		}
		slow := take(t, sh, "sleep 30\n", shellenv.Policy{})
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		if n := slow.Names(ctx, slow.cwd); n != nil {
			t.Errorf("while it is taken: %v", n)
		}
		never := usershell.NewSnapshots(usershell.SnapshotOptions{Shell: sh, Dir: t.TempDir(), ID: "s-2"})
		defer never.Close()
		if n := never.Names(soon, ""); n != nil || soon.Err() != nil { // it does not wait for what nobody takes
			t.Errorf("none asked for: %v, %v", n, soon.Err())
		}
	})
}

func TestReadsFiles(t *testing.T) {
	for _, tt := range []struct {
		kind  usershell.Kind
		login bool
		want  bool
	}{{usershell.Zsh, false, true}, {usershell.Zsh, true, true}, {usershell.Bash, false, false}, {usershell.Bash, true, true}, {usershell.Sh, false, false}, {usershell.Sh, true, true}} {
		if got := (usershell.Shell{Kind: tt.kind}).ReadsFiles(tt.login); got != tt.want {
			t.Errorf("%s, login %t: %t", tt.kind, tt.login, got)
		}
	}
}
