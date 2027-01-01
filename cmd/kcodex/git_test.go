package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 112: git status runs without anybody being asked, until the repository has git start
// something: then the user reads what, and where that is written.

// gitHome has git find none of the settings of whoever runs the tests.
func gitHome(t *testing.T) {
	t.Helper()
	bashed(t, nil)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
}

func TestExecGit(t *testing.T) {
	gitHome(t)
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "printf '#!/bin/sh\\n' > tool && chmod +x tool && git init -q && git add . && printf '[core]\\n\\tfsmonitor = ./tool\\n[x]\\n\\ty = 1\\n' >> .git/config", "")),
		modeltest.Calls(shellCall("c2", "git status --short", "")),
		modeltest.Calls(shellCall("c3", "git status --short", "")),
		modeltest.Calls(shellCall("c4", "git config --unset core.fsmonitor; git config --unset x.y", "")),
		modeltest.Calls(shellCall("c5", "git status --short", "")), modeltest.Answer("好了。"))
	code, screen, _ := looking(t, m, "y\na\ny\n")
	if code != 0 || strings.Count(screen, "may this command run?") != 3 {
		t.Fatalf("exit %d: %s", code, screen)
	}
	for _, want := range []string{"│ git status --short\nyou are asked because core.fsmonitor, in line ", " of .git/config, has git start ./tool (and 1 more)\n      also: nobody knows what x.y, in line ", " of .git/config, has git do\n", "\nin /w, with bash", "/w/tool, which is not shown here\n"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the terminal does not show %q:\n%s", want, screen)
		}
	}
	var list, out, errs bytes.Buffer
	if code := run([]string{"sessions", "list"}, &list, &errs); code != 0 {
		t.Fatal(errs.String())
	}
	if code := run([]string{"sessions", "approvals", "-all", strings.Fields(list.String())[0]}, &out, &errs); code != 0 {
		t.Fatal(errs.String())
	}
	if want := "nobody was asked: it only looks, with GIT_OPTIONAL_LOCKS=0 GIT_NO_LAZY_FETCH=1 core.fsmonitor=false core.hooksPath=" + os.DevNull + " hook.post-index-change.enabled=false diff.submodule=short\n"; strings.Count(out.String(), want) != 1 || !strings.Contains(out.String(), "the user had agreed to it before") {
		t.Errorf("it does not say %q:\n%s", want, out.String())
	}
}

// TestExecGitLong: what does not fit is said to be more, and there for the asking: a program
// may have its last word far to the right.
func TestExecGitLong(t *testing.T) {
	long := strings.Repeat("-x ", 60)
	one, two := `[core]\n\tfsmonitor = ./tool `+long+`--one\n`, `[diff]\n\texternal = ./tool `+long+`--two\n`
	for name, tt := range map[string]struct {
		settings string
		cut      int      // how many lines are not all there at first
		whole    []string // what is there for the asking, and was not
	}{
		"the first":  {one, 1, []string{long + "--one\n"}},
		"the second": {`[core]\n\tfsmonitor = ./tool\n` + two, 1, []string{long + "--two\n"}},
		"four, two of them long": {one + two + `[gpg]\n\tprogram = ./three\n[diff "x"]\n\ttextconv = ./four\n`, 2,
			[]string{long + "--one (and 3 more)\n", long + "--two\n", "has git start ./four\n"}},
		"four": {`[core]\n\tfsmonitor = ./one\n[diff]\n\texternal = ./two\n[gpg]\n\tprogram = ./three\n[diff "x"]\n\ttextconv = ./four\n`, 0, []string{"has git start ./four\n"}},
	} {
		t.Run(name, func(t *testing.T) {
			gitHome(t)
			m := modeltest.New(t, modeltest.Calls(shellCall("c1", "git init -q && printf '"+tt.settings+"' >> .git/config", "")),
				modeltest.Calls(shellCall("c2", "git status --short", "")), modeltest.Answer("好了。"))
			_, screen, _ := looking(t, m, "y\nv\nn\n")
			_, screen, _ = strings.Cut(screen, "│ git status --short\n")
			first, whole, ok := strings.Cut(screen, "│ git status --short\n")
			if also := min(strings.Count(whole, "\n      also: "), 2); !ok || strings.Count(first, "…\n") != tt.cut || strings.Count(first, "\n      also: ") != also {
				t.Errorf("the terminal shows\n%s", first)
			}
			for _, want := range tt.whole {
				if strings.Contains(first, want) || !strings.Contains(whole, want) {
					t.Errorf("no %q at first, and then: the terminal shows\n%s\nand then\n%s", want, first, whole)
				}
			}
		})
	}
}

func TestDebugAskedGit(t *testing.T) {
	gitHome(t)
	configHome(t, "", "")
	workDir(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	gittest.Commit(t, dir)
	if code, out, errs := runKcodex(t, "debug", "asked", "git diff --stat"); code != 0 || !strings.HasPrefix(out, "│ git diff --stat\nruns without asking, with GIT_OPTIONAL_LOCKS=0 ") {
		t.Errorf("exit %d:\n%s%s", code, out, errs)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "hooks", "post-index-change"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := runKcodex(t, "debug", "asked", "git diff --stat"); code != 3 || !strings.HasSuffix(out, "you are asked because git runs a hook when it has looked: .git/hooks/post-index-change\nthere is no \"p\", yes from now on: git diff is not on the list of what one can say yes to for good\n") {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if _, out, _ := runKcodex(t, "debug", "asked", "git diff && git status"); !strings.Contains(out, ".git/hooks/post-index-change\n      and git status: the same\n") {
		t.Errorf("of two that are asked about for one thing it says\n%s", out)
	}
	sub := filepath.Join(dir, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	gittest.Run(t, sub, "init", "-q")
	gittest.Run(t, sub, "config", "core.fsmonitor", "./tool")
	if _, out, _ := runKcodex(t, "debug", "asked", "git diff && git -C sub status"); !strings.Contains(out, "\n      and git -C sub status: core.fsmonitor, in line ") || strings.Contains(out, "the same") {
		t.Errorf("of two that are asked about for two things it says\n%s", out)
	}
}
