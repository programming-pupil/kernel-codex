package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestExecResumeByName: exec resume NAME goes on with the session named
// that (Lesson 44): of two, the one written to last; where neither ran,
// none, unless -all.
func TestExecResumeByName(t *testing.T) {
	home := configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"),
		modeltest.Answer("四。"), modeltest.Answer("五。"), modeltest.Answer("六。")))
	workDir(t)
	dir := filepath.Join(home, rollout.SubDir)
	name := func(id, n string) {
		t.Helper()
		if err := rollout.AppendName(dir, id, n, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := execRun(t, "第一个")
	b, _ := execRun(t, "第二个")
	name(a, "login fix")
	if got, _ := execRun(t, "resume", "login fix", "接着"); got != a {
		t.Errorf("resume by its name: session %s, want %s", got, a)
	}
	name(b, "login fix")
	execRun(t, "resume", b, "b 接着") // b, written to last
	if got, _ := execRun(t, "resume", "login fix", "再接着"); got != b {
		t.Errorf("resume by a name two have: session %s, want %s, written to last", got, b)
	}

	t.Chdir(t.TempDir())
	var stdout, stderr bytes.Buffer
	code := run([]string{"exec", "resume", "login fix", "这里呢"}, &stdout, &stderr)
	if want := `"login fix" is no session id, and no session that ran here (-all: anywhere) is named that`; code != 1 || !strings.Contains(stderr.String(), want) {
		t.Errorf("resume by name where none ran: exit %d, %q; want 1, saying %q", code, firstLine(stderr.String()), want)
	}
	if got, _ := execRun(t, "resume", "-all", "login fix", "哪里都行"); got != b {
		t.Errorf("-all: session %s, want %s", got, b)
	}
}

// sessionsRun runs kcodex sessions with args: its exit code, stdout,
// stderr.
func sessionsRun(args ...string) (int, string, string) {
	var stdout, stderr bytes.Buffer
	code := run(append([]string{"sessions"}, args...), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// TestSessionsCommands: kcodex sessions lists the sessions a page at a
// time, searches what was said, names, archives, unarchives and deletes
// them, by id or title.
func TestSessionsCommands(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("表单发到 /api/session。"), modeltest.Answer("二。"),
		modeltest.Answer("三。"), modeltest.Answer("同。"), modeltest.Answer("同。")))
	workDir(t)
	login, _ := execRun(t, "登录页的表单发到哪？")
	second, _ := execRun(t, "第二个")
	third, _ := execRun(t, "第三个")

	code, out, errOut := sessionsRun("list", "-n", "2")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) != 2 || !strings.HasPrefix(lines[0], third) || !strings.HasSuffix(lines[0], "第三个") ||
		!strings.HasPrefix(lines[1], second) || !strings.HasPrefix(errOut, "more: kcodex sessions list -n 2 -cursor ") {
		t.Fatalf("list -n 2: %d\n%s%s", code, out, errOut)
	}
	more := strings.Fields(strings.TrimPrefix(strings.TrimSpace(errOut), "more: kcodex sessions "))
	if code, out, errOut = sessionsRun(more...); code != 0 || !strings.HasPrefix(out, login) || strings.Count(out, "\n") != 1 || errOut != "" {
		t.Errorf("the page after: %d\n%s%s", code, out, errOut)
	}
	if code, out, _ = sessionsRun("search", "/API/"); code != 0 || !strings.HasPrefix(out, login) ||
		!strings.Contains(out, "\n    表单发到 /api/session。\n") {
		t.Errorf("search /API/: %d\n%s", code, out)
	}

	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"rename", login, " 登录页 "}, 0, "Renamed session " + login + " to '登录页'."},
		{[]string{"archive", "登录页"}, 0, "Archived session 登录页 (" + login + ")."},
		{[]string{"archive", "登录页"}, 1, "No active session found matching '登录页'."},
		{[]string{"unarchive", "登录页"}, 0, "Unarchived session 登录页 (" + login + ")."},
		{[]string{"archive", "第二个"}, 0, "Archived session 第二个 (" + second + ")."},
		{[]string{"unarchive", second}, 0, "Unarchived session " + second + "."},
		{[]string{"unarchive", second}, 1, "No archived session found matching '" + second + "'."},
		{[]string{"archive", second}, 0, "Archived session " + second + "."},
		{[]string{"delete", "第二个"}, 1, "cannot confirm session deletion without an interactive terminal"},
		{[]string{"delete", "-force", "第二个"}, 2, "-force requires a session UUID"},
		{[]string{"delete", "-force", second}, 0, "Deleted session " + second + "."},
		{[]string{"delete", "-force", second}, 1, "No active or archived session found matching '" + second + "'."},
	} {
		code, out, errOut := sessionsRun(c.args...)
		if code != c.code || !strings.Contains(out+errOut, c.says) {
			t.Errorf("sessions %q: %d, %q; want %d, saying %q", c.args, code, out+errOut, c.code, c.says)
		}
	}
	if _, out, _ := sessionsRun("list"); strings.Count(out, "\n") != 2 || !strings.Contains(out, "  登录页\n") {
		t.Errorf("list after: %s", out)
	}

	// Two sessions say the same first: by that title, neither.
	a, _ := execRun(t, "同一句")
	b, _ := execRun(t, "同一句")
	if code, _, errOut := sessionsRun("archive", "同一句"); code != 1 || !strings.Contains(errOut, "Multiple sessions match '同一句'") ||
		!strings.Contains(errOut, a) || !strings.Contains(errOut, b) {
		t.Errorf("archive of a title two have: %d, %q", code, errOut)
	}
}

// TestSessionsDeleteAsks: on a terminal, delete asks first: yes deletes,
// anything else does not.
func TestSessionsDeleteAsks(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("好。")))
	workDir(t)
	id, _ := execRun(t, "删我")
	saved, savedIn := isTerminal, stdin
	t.Cleanup(func() { isTerminal, stdin = saved, savedIn })
	isTerminal = func(any) bool { return true }
	stdin = strings.NewReader("n\n")
	code, out, errOut := sessionsRun("delete", id)
	if code != 0 || out != "Delete cancelled.\n" || errOut != "Permanently delete session "+id+"?\nThis cannot be undone.\nContinue? [y/N]: " {
		t.Errorf("answer n: %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := sessionsRun("rename", id, "旧的"); code != 0 {
		t.Fatalf("rename: %d, %q", code, errOut)
	}
	stdin = strings.NewReader("YES\n")
	code, out, errOut = sessionsRun("delete", id)
	if code != 0 || out != "Deleted session 旧的 ("+id+").\n" || !strings.HasPrefix(errOut, "Permanently delete session '旧的' ("+id+")?\n") {
		t.Errorf("answer YES: %d, %q, %q", code, out, errOut)
	}
	if code, _, _ := sessionsRun("list"); code != 0 || len(sessionFiles(t, os.Getenv("KCODEX_HOME"))) != 0 {
		t.Errorf("its file is still there")
	}
}
