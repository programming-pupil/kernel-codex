package main

import (
	"bytes"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 111: in a terminal the commands that only look are not asked about, and of a line
// that is, the user sees which of its commands it is for; where nobody can be asked, those
// that only look run all the same.

// bashed has the commands of the test run in bash, with the startup files given.
func bashed(t *testing.T, files map[string]string) {
	t.Helper()
	home := shelltest.Home(t, files)
	for name, value := range map[string]string{"HOME": home, "ZDOTDIR": home, "SHELL": shelltest.Need(t, usershell.Bash).Path} {
		t.Setenv(name, value)
	}
	shelltest.Guard(t, os.Environ())
}

// looking is approving, with the list on.
func looking(t *testing.T, m *modeltest.Model, typed string, args ...string) (code int, screen string, files []string) {
	t.Helper()
	return approving(t, m, typed, append([]string{"-enable", "read_only_commands"}, args...)...)
}

func TestExecLooks(t *testing.T) {
	bashed(t, nil)
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "cat go.mod | head -1", "")),
		modeltest.Calls(shellCall("c2", "touch a.txt", "")),
		modeltest.Calls(shellCall("c3", "cat go.mod; ls -Z; touch b.txt; wc -l go.mod", "")),
		modeltest.Calls(shellCall("c4", "cat go.mod > c.txt", "")), modeltest.Answer("好了。"))
	code, screen, files := looking(t, m, "y\nn\ny\n")
	if code != 0 || strings.Join(files, " ") != "a.txt c.txt" {
		t.Fatalf("exit %d, files %q: %s", code, files, screen)
	}
	if n := strings.Count(screen, "may this command run?"); n != 3 {
		t.Errorf("asked %d times:\n%s", n, screen)
	}
	for _, want := range []string{
		// One command that is not on the list: that is plain from the command.
		"may this command run?\n│ touch a.txt\nin /w, with bash",
		"│ cat go.mod; ls -Z; touch b.txt; wc -l go.mod\nasked for ls -Z: ",
		"\n      and touch b.txt: touch is not known to only look\nbesides, 2 commands that only look\nin /w",
		"│ cat go.mod > c.txt\nyou are asked because > writes to a file\nin /w",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the terminal does not show %q:\n%s", want, screen)
		}
	}
	if got := outputOf(t, m.Prompts()[1].Input, "c1"); !strings.HasSuffix(got, "Output:\nmodule example\n") {
		t.Errorf("the model reads %q", got)
	}

	var list, out, errs bytes.Buffer
	if code := run([]string{"sessions", "list"}, &list, &errs); code != 0 {
		t.Fatal(errs.String())
	}
	id := strings.Fields(list.String())[0]
	for _, all := range []bool{false, true} {
		out.Reset()
		args := []string{"sessions", "approvals", id}
		if all {
			args = []string{"sessions", "approvals", "-all", id}
		}
		if code := run(args, &out, &errs); code != 0 {
			t.Fatal(errs.String())
		}
		const said, left = "  nobody was asked: it only looks\n  cat go.mod | head -1\n", "\n1 command ran without asking, for all they do is look: -all lists them\n"
		if got := out.String(); strings.Contains(got, said) != all || strings.HasSuffix(got, left) == all || strings.Count(got, "said the user") != 3 {
			t.Errorf("all %t:\n%s", all, got)
		}
	}
}

func outputOf(t *testing.T, input []codexapi.Item, id string) string {
	t.Helper()
	for _, it := range input {
		if it.IsToolOutput() && it.CallID == id {
			return it.Output
		}
	}
	t.Fatalf("nothing of %s in %+v", id, input)
	return ""
}

// TestExecLooksParts: of many commands a few are shown, and all to who asks for all.
func TestExecLooksParts(t *testing.T) {
	bashed(t, nil)
	line := "touch a1"
	for _, c := range strings.Fields("a2 a3 a4 a5 a6 a7 a8") {
		line += "; touch " + c
	}
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", line, "")), modeltest.Answer("好了。"))
	code, screen, files := looking(t, m, "n\n")
	if code != 0 || len(files) != 0 || !strings.Contains(screen, "\nasked for touch a1: ") || !strings.Contains(screen, "\n      and touch a6: ") || !strings.Contains(screen, "\n      and 2 more\n") || strings.Contains(screen, "besides") {
		t.Errorf("exit %d, %q:\n%s", code, files, screen)
	}
	m = modeltest.New(t, modeltest.Calls(shellCall("c1", line, "")), modeltest.Answer("好了。"))
	if _, screen, files := looking(t, m, "v\nn\n"); len(files) != 0 || !strings.Contains(screen, "\n      and touch a8: ") {
		t.Errorf("all of it: %q:\n%s", files, screen)
	}
}

// TestDebugAsked: which commands the user would be asked about here, and for what.
func TestDebugAsked(t *testing.T) {
	bashed(t, map[string]string{".bashrc": "alias ls='ls -G'\nalias head='touch x; head'\n"})
	configHome(t, "", "")
	workDir(t)
	ask := func(args ...string) (int, string, string) {
		code, out, errs := runKcodex(t, append([]string{"debug", "asked"}, args...)...)
		return code, out, errs
	}
	if code, out, errs := ask("ls | sort", "cat go.mod"); code != 0 || out != "│ ls | sort\nruns without asking\n\n│ cat go.mod\nruns without asking\n" || errs != "" {
		t.Errorf("exit %d:\n%s%s", code, out, errs)
	}
	want := "│ cat go.mod; head go.mod; uniq a b\nyou are asked\n" +
		"asked for head go.mod: head is an alias here, for touch x; head\n      and uniq a b: "
	code, out, _ := ask("cat go.mod; head go.mod; uniq a b")
	if code != 3 || !strings.HasPrefix(out, want) || !regexp.MustCompile(`\nbesides, 1 command that only looks\nthere is no "p", yes from now on: head is not on .*\n$`).MatchString(out) {
		t.Errorf("exit %d:\n%s", code, out)
	}
	if code, out, _ := ask("-disable", "read_only_commands", "ls"); code != 3 || out != "│ ls\nyou are asked\nthere is no \"p\", yes from now on: ls is not on the list of what one can say yes to for good\n" {
		t.Errorf("turned off: exit %d:\n%s", code, out)
	}
	if code, _, errs := ask(); code != 2 || !strings.HasPrefix(errs, "Usage: kcodex debug asked") {
		t.Errorf("no command: exit %d: %s", code, errs)
	}
	for _, name := range []string{"x", "b"} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("it ran: there is %s", name)
		}
	}
}
