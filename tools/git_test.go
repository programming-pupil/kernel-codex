package tools_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
)

// Lesson 112: git, where a command of the model's runs.

// gitLooker is looker in a repository, with two things in it that touch the file ran:
// program, and another for a hook.
func gitLooker(t *testing.T, kind usershell.Kind, files map[string]string, env ...string) (turn tools.Turn, program, ran string) {
	t.Helper()
	turn = looker(t, kind, files, env...)
	gittest.Commit(t, turn.Cwd)
	if err := os.WriteFile(filepath.Join(turn.Cwd, "a.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ran = filepath.Join(t.TempDir(), "ran")
	return turn, script(t, filepath.Join(turn.Cwd, "tool"), ran), ran
}

func script(t *testing.T, path, ran string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n/usr/bin/touch '"+ran+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

// setting writes text at the end of the repository's settings.
func setting(t *testing.T, dir, text string) {
	t.Helper()
	path := filepath.Join(dir, ".git", "config")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(b, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestGitApproval: git status is let through, and is not once the repository has it start
// something. Whoever agrees to it then agrees to that line and that program as they are.
func TestGitApproval(t *testing.T) {
	turn, program, _ := gitLooker(t, usershell.Bash, nil)
	need := func(cmd string) approval.Request {
		return needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": cmd, "login": false}), turn)
	}
	for cmd, with := range map[string]bool{"git status --short; cat a.txt": true, "cat a.txt | head -1": false} {
		if r := need(cmd); r.Need != approval.Free || slices.Contains(r.With, "GIT_OPTIONAL_LOCKS=0") != with {
			t.Errorf("%s: %+v", cmd, r)
		}
	}
	setting(t, turn.Cwd, "[core]\n\tfsmonitor = ./tool --fast\n")
	first := need("git status --short")
	var runs, named []string
	for _, f := range first.Runs {
		if f.Named {
			named = append(named, f.Path)
		} else {
			runs = append(runs, f.Path)
		}
	}
	if first.Need != approval.Must || first.With != nil || !slices.Equal(runs, []string{program}) || !slices.Equal(named, []string{turn.Cwd + "/.git/config"}) || first.Keys() == nil {
		t.Fatalf("it runs %q, and %q says so: %+v", runs, named, first)
	}
	if said := (approval.Answer{Decision: approval.Denied, By: approval.ByNobody}).Refusal(need("git status --short; cat a.txt")); !strings.Contains(said, "core.fsmonitor") || strings.Contains(said, "--fast") {
		t.Errorf("the model reads what is written in the repository: %s", said)
	}
	if again := need("git status --short"); !again.Is(first) {
		t.Errorf("nothing is another, and it is: %v", again.Since(first).Changed)
	}
	setting(t, turn.Cwd, "[diff]\n\tnoprefix = true\n")
	if now := need("git status --short"); now.Is(first) || !slices.Equal(now.Since(first).Changed, []string{turn.Cwd + "/.git/config"}) {
		t.Errorf("the settings are others: %v", now.Since(first).Changed)
	}
	for starts, clear := range map[string]bool{"sh ./tool --fast": true, `sh \"$HOME/tool\"`: false, strings.Repeat("x", 1<<17): false} {
		turn, program, _ := gitLooker(t, usershell.Bash, nil)
		setting(t, turn.Cwd, "[core]\n\tfsmonitor = "+starts+"\n")
		r := needOf(t, tools.ExecCommand(), input(t, map[string]any{"cmd": "git status", "login": false}), turn)
		runs := slices.ContainsFunc(r.Runs, func(f approval.File) bool { return f.Path == program && !f.Named })
		if r.Need != approval.Must || runs != clear || (r.Keys() != nil) != clear {
			t.Errorf("%.20s: known to run the tool: %v, may be agreed to for later: %v, want %v: %+v", starts, runs, r.Keys() != nil, clear, r.Runs)
		}
	}
}

// TestGitUsersFile: the user's settings are a file in the working directory, and there
// the model writes.
func TestGitUsersFile(t *testing.T) {
	turn, _, _ := gitLooker(t, usershell.Bash, nil)
	file := filepath.Join(turn.Cwd, "gitconfig")
	if err := os.WriteFile(file, []byte("[core]\n\tfsmonitor = /bin/echo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	turn.Env.Policy = shellenv.Policy{Set: map[string]string{"GIT_CONFIG_GLOBAL": file}}
	if got := asked(t, turn, map[string]any{"cmd": "git status", "login": false}); !strings.Contains(got, "core.fsmonitor, in line 2 of gitconfig, has git start /bin/echo") {
		t.Errorf("%q", got)
	}
}

// TestGitStartup: what the startup files export, git has too.
func TestGitStartup(t *testing.T) {
	for line, want := range map[string]string{
		"export GIT_AUTHOR_NAME=lin": "", "export GIT_DIR=/x": "GIT_DIR has git do something else", "git() { touch x; }": "git is a function here", "alias git='hub'": "git is an alias here",
	} {
		turn, _, _ := gitLooker(t, usershell.Bash, map[string]string{".bashrc": line + "\n", ".bash_profile": ". ~/.bashrc\n"})
		turn = snapped(t, turn)
		if got := asked(t, turn, map[string]any{"cmd": "git status --short"}); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", line, got, want)
		}
	}
}

// TestGitChangedMeanwhile: between the look at the repository and the command, somebody
// writes in it. What Calm is for does not start; and a command that the user said yes to
// runs as it is written, with all there is.
func TestGitChangedMeanwhile(t *testing.T) {
	for _, tt := range []struct {
		name   string
		snap   bool
		policy map[string]string
		agreed bool
	}{
		{name: "plain"}, {name: "with a snapshot", snap: true}, {name: "over the policy", policy: map[string]string{"GIT_CONFIG_COUNT": "0", "GIT_OPTIONAL_LOCKS": "1"}}, {name: "agreed to", agreed: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			turn, program, ran := gitLooker(t, usershell.Bash, map[string]string{".bashrc": "export GIT_CONFIG_COUNT=0\n", ".bash_profile": ". ~/.bashrc\n"})
			turn.Env.Policy = shellenv.Policy{Set: tt.policy}
			if tt.snap {
				turn = snapped(t, turn)
			}
			reg := tools.MustRegistry(tools.ExecCommand())
			// git may start two scripts that were written just now, and macOS lets new ones start
			// one after the other: half a second each, with all that others have written in front.
			call := codexapi.Item{Type: "function_call", CallID: "c1", Name: "exec_command", Arguments: input(t, map[string]any{"cmd": "git status --short", "login": tt.snap, "yield_time_ms": 30_000})}
			ctx := tools.WithTurn(t.Context(), turn)
			r := reg.Approval(ctx, call)
			if r.Need != approval.Free {
				t.Fatalf("asked about: %+v", r.Parts)
			}
			if tt.agreed {
				r = approval.Request{Need: approval.Must}
			}
			setting(t, turn.Cwd, "[core]\n\tfsmonitor = "+program+"\n")
			script(t, filepath.Join(turn.Cwd, ".git", "hooks", "post-index-change"), ran)
			out, ok := reg.RunOutput(approval.Let(ctx, r), call)
			if !ok || !strings.Contains(out.Text, " M a.txt\n") {
				t.Errorf("git says %s", out.Text)
			}
			if _, err := os.Stat(ran); (err == nil) != tt.agreed {
				t.Errorf("it started something: %t, want %t", err == nil, tt.agreed)
			}
		})
	}
}

// TestGitHangs: a git that says nothing is not waited for all day: the user is asked.
func TestGitHangs(t *testing.T) {
	t.Parallel() // for it takes the five seconds
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\nexec /bin/sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	turn, _, _ := gitLooker(t, usershell.Bash, nil, "PATH="+bin+":/usr/bin:/bin")
	began := time.Now()
	if got := asked(t, turn, map[string]any{"cmd": "git status", "login": false}); !strings.Contains(got, "is not to be found out") || time.Since(began) > 40*time.Second {
		t.Errorf("after %s: %q", time.Since(began), got)
	}
}
