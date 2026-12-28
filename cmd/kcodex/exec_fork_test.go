package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/userinput"
)

// Lesson 45: kcodex exec fork.

// userSaid is what the user said in a request, in order.
func userSaid(p model.Prompt) []string {
	var said []string
	for _, it := range p.Input {
		if it.Type == "message" && it.Role == "user" && !userinput.ByKcodex(it.Content) {
			said = append(said, it.Content[0].Text)
		}
	}
	return said
}

// forkFile is the file of session id below home.
func forkFile(t *testing.T, home, id string) string {
	t.Helper()
	for _, f := range sessionFiles(t, home) {
		if rollout.IDFromPath(f) == id {
			return f
		}
	}
	t.Fatalf("no file of session %s", id)
	return ""
}

// TestExecFork: kcodex exec fork ID starts a new session from that one:
// the model reads what was said in it, the new one has its own id and
// file, which points at the other's; the other is left as it was. With no
// prompt, it only forks, and says the id; the fork resumes with all its
// history. -before takes the session up to a turn, -copy copies. The
// session forked is not deleted while a fork points at it.
func TestExecFork(t *testing.T) {
	home := configHome(t, "", "")
	m := modeltest.New(t,
		modeltest.Answer("记住了。"), modeltest.Answer("也记住了。"),
		modeltest.Answer("蓝色和猫。"), modeltest.Answer("蓝色。"), modeltest.Answer("还是蓝色。"))
	useModel(t, m)
	workDir(t)
	src, _ := execRun(t, "我喜欢蓝色，记住。")
	execRun(t, "resume", src, "我还喜欢猫。")
	before := readLines(t, forkFile(t, home, src))

	fork, _ := execRun(t, "fork", src, "我喜欢什么？")
	if fork == src {
		t.Fatalf("the fork has the source's id %s", src)
	}
	if got, want := userSaid(m.Prompts()[2]), []string{"我喜欢蓝色，记住。", "我还喜欢猫。", "我喜欢什么？"}; !slices.Equal(got, want) {
		t.Errorf("the fork's request: the user said %q, want %q", got, want)
	}
	meta, err := rollout.ReadMeta(forkFile(t, home, fork))
	if err != nil || meta.ForkedFromID != src || meta.HistoryBase == nil || meta.HistoryBase.ThreadID != src {
		t.Errorf("the fork's first line: %+v, %v; want it forked from %s, pointing at its file", meta, err, src)
	}
	if after := readLines(t, forkFile(t, home, src)); len(after) != len(before) {
		t.Errorf("the source has %d lines after the fork, %d before", len(after), len(before))
	}

	// No prompt: only the fork, its id on stdout; then resumed.
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "fork", src}, &stdout, &stderr); code != 0 {
		t.Fatalf("exec fork with no prompt: exit %d, %s", code, stderr.String())
	}
	only := strings.TrimSpace(stdout.String())
	if !strings.Contains(stderr.String(), "forked session "+src+" into "+only) || len(m.Prompts()) != 3 {
		t.Errorf("fork only: stdout %q, stderr %q, %d requests; want the id, and none sent", only, stderr.String(), len(m.Prompts()))
	}
	execRun(t, "resume", only, "我喜欢什么颜色？")
	if got, want := userSaid(m.Prompts()[3]), []string{"我喜欢蓝色，记住。", "我还喜欢猫。", "我喜欢什么颜色？"}; !slices.Equal(got, want) {
		t.Errorf("the fork resumed: the user said %q, want %q", got, want)
	}

	copied, _ := execRun(t, "fork", "-copy", "-before", "2", src, "还记得吗？")
	if got, want := userSaid(m.Prompts()[4]), []string{"我喜欢蓝色，记住。", "还记得吗？"}; !slices.Equal(got, want) {
		t.Errorf("-before 2: the user said %q, want %q", got, want)
	}
	if meta, err := rollout.ReadMeta(forkFile(t, home, copied)); err != nil || meta.HistoryBase != nil {
		t.Errorf("-copy: the first line points at %+v (%v): want nothing", meta.HistoryBase, err)
	}

	code, _, says := sessionsRun("delete", "-force", src)
	if code != 1 || !strings.Contains(says, "forked history still references it") {
		t.Errorf("delete of the session forked: exit %d, %q; want 1, it is referenced", code, says)
	}
	for _, id := range []string{fork, only} {
		if code, _, says := sessionsRun("delete", "-force", id); code != 0 {
			t.Fatalf("delete of fork %s: exit %d, %s", id, code, says)
		}
	}
	if code, _, says := sessionsRun("delete", "-force", src); code != 0 {
		t.Errorf("delete of the source, its forks gone but a copy: exit %d, %s", code, says)
	}
}

// TestExecForkEphemeral: -ephemeral forks in memory: the model reads the
// history, and no file is written. With no prompt, it is refused.
func TestExecForkEphemeral(t *testing.T) {
	home := configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("记住了。"), modeltest.Answer("蓝色。"))
	useModel(t, m)
	workDir(t)
	src, _ := execRun(t, "我喜欢蓝色，记住。")
	if _, _ = execRun(t, "fork", "-ephemeral", src, "我喜欢什么颜色？"); len(sessionFiles(t, home)) != 1 {
		t.Errorf("an ephemeral fork left %q", sessionFiles(t, home))
	}
	if got, want := userSaid(m.Prompts()[1]), []string{"我喜欢蓝色，记住。", "我喜欢什么颜色？"}; !slices.Equal(got, want) {
		t.Errorf("the ephemeral fork's request: the user said %q, want %q", got, want)
	}
}

// TestExecForkUsage: what exec fork refuses, and how.
func TestExecForkUsage(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("一。")))
	workDir(t)
	src, _ := execRun(t, "一")
	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"fork"}, 2, "give the session's id, or its name"},
		{[]string{"fork", "-through", "1", "-before", "1", src}, 2, "-through or -before, not both"},
		{[]string{"fork", "-ephemeral", src}, 2, "Ephemeral forks require a prompt"},
		{[]string{"fork", "-through", "9", src}, 1, "no such turn"},
		{[]string{"fork", "019b4a2e-0000-7000-8000-000000000045", "hi"}, 1,
			"Session not found: 019b4a2e-0000-7000-8000-000000000045"},
		{[]string{"fork", "my-session", "hi"}, 1, `exec fork: "my-session" is no session id`},
	} {
		var stdout, stderr bytes.Buffer
		code := run(append([]string{"exec"}, c.args...), &stdout, &stderr)
		if code != c.code || !strings.Contains(stderr.String(), c.says) {
			t.Errorf("exec %q: exit %d, stderr %q; want %d, saying %q", c.args, code, firstLine(stderr.String()), c.code, c.says)
		}
	}
}
