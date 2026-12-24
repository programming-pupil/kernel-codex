// Package usershell runs command lines the way the user's terminal would: in
// the user's own shell, with what its startup files set up (Lesson 54).
//
// A shell started with -c reads next to nothing: the PATH a version
// manager adds in ~/.zshrc, the aliases and the functions there are not
// known to it, and "node" that works in the terminal is "command not
// found" to the model. Started as a login shell (-l) it reads some of the
// files, not that one, and each command waits for them. So kcodex runs the
// files once per session, in the background, and writes down what they
// set up: a Snapshot. Codex does (shell-command/src/shell_detect.rs,
// core/src/shell_snapshot.rs), with differences the comments tell.
//
// The package reads no environment variable: the program says what the
// user's shell is.
package usershell

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
)

// Kind is a family of shells kcodex knows how to start.
type Kind string

const (
	Sh   Kind = "sh"
	Bash Kind = "bash"
	Zsh  Kind = "zsh"
)

// KindOf is the kind of the shell at path, going by its name alone, as
// Codex does (detect_shell_type): /opt/homebrew/bin/bash is a bash. "" for
// one kcodex does not know: fish, say, whose language is another.
func KindOf(path string) Kind {
	switch k := Kind(filepath.Base(path)); k {
	case Sh, Bash, Zsh:
		return k
	}
	return ""
}

// Shell is a shell to run command lines in. The zero Shell is /bin/sh, not
// as a login shell: no file of the user's is read.
type Shell struct {
	Kind Kind
	Path string
}

// places are where a shell of each kind is looked for, in order. Codex
// asks PATH first (which); the package does not know it.
var places = map[Kind][]string{
	Sh:   {"/bin/sh"},
	Bash: {"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash", "/opt/homebrew/bin/bash"},
	Zsh:  {"/bin/zsh", "/usr/bin/zsh", "/usr/local/bin/zsh", "/opt/homebrew/bin/zsh"},
}

// User is the shell of a user whose login shell is at path, $SHELL as a
// rule: that one, if it is of a kind kcodex knows and is there; if not,
// the first that is there of the system's usual ones. On macOS that is
// zsh, then bash; elsewhere bash, then zsh; /bin/sh at last. Codex asks
// the account for the path (getpwuid_r), not $SHELL; a program that
// started kcodex with another $SHELL meant that one.
func User(path string) Shell {
	usual := []Kind{Bash, Zsh}
	if runtime.GOOS == "darwin" {
		usual = []Kind{Zsh, Bash}
	}
	return user(path, usual, places, isFile)
}

func user(path string, usual []Kind, places map[Kind][]string, there func(string) bool) Shell {
	if k := KindOf(path); k != "" && there(path) {
		return Shell{k, path}
	}
	for _, k := range usual {
		if i := slices.IndexFunc(places[k], there); i >= 0 {
			return Shell{k, places[k][i]}
		}
	}
	return Shell{Sh, "/bin/sh"}
}

// Named is the shell a model asks for by name, "bash" or a path. Only its
// kind counts: the one started is the user's, s, if it is of that kind,
// else the first of that kind that is there; /bin/sh if there is none, or
// the kind is not known. So a call cannot have a file of its choice run by
// calling it a shell: what runs is a shell of the system's, or the user's.
// Codex does the same (get_shell_by_model_provided_path).
func (s Shell) Named(name string) Shell {
	k := KindOf(name)
	if k != "" && k == s.Kind {
		return s
	}
	if i := slices.IndexFunc(places[k], isFile); i >= 0 {
		return Shell{k, places[k][i]}
	}
	return Shell{Sh, "/bin/sh"}
}

func isFile(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && !fi.IsDir()
}

// Known says whether s is a shell, not the zero Shell.
func (s Shell) Known() bool { return s.Kind != "" }

// Args is the command that runs line in s: -c, or -lc for a login shell.
// A login shell reads more of the user's files, not all: zsh's -lc reads
// ~/.zprofile and ~/.zlogin, and leaves out ~/.zshrc, which is for a shell
// a person types at.
func (s Shell) Args(line string, login bool) []string {
	if !s.Known() {
		s = Shell{Sh, "/bin/sh"}
	}
	if login {
		return []string{s.Path, "-lc", line}
	}
	return []string{s.Path, "-c", line}
}
