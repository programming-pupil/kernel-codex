package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 107: a new context window, as the user sees it.

// TestExecNewWindow: the model asks for one in the middle of a turn. exec says so, and what is
// not in it; the next request has not what was read before; and the rollback has it all back.
func TestExecNewWindow(t *testing.T) {
	configHome(t, "", "")
	calls := func(items ...codexapi.Item) modeltest.Reply { return modeltest.Calls(items...) }
	read := func(id string) codexapi.Item {
		return modeltest.Call(id, "read_file", `{"path":"menu.txt"}`)
	}
	m := modeltest.New(t, calls(read("c1")), modeltest.Answer("只有鱼。"),
		calls(read("c2")), calls(modeltest.Call("c3", "new_context", `{"note":"菜单看过了。\n下一步：改 b。\u001b[2J"}`)), modeltest.Answer("改好了。"), modeltest.Answer("鱼。"))
	useModel(t, m)
	workDir(t)
	if err := os.WriteFile("menu.txt", []byte("鱼\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id, _ := execRun(t, "-enable", "token_budget", "有什么？")
	stdout, stderr := exec0(t, "exec", "resume", "-enable", "token_budget", id, "换个新窗口，改 b")
	if stdout != "改好了。\n" {
		t.Errorf("stdout %q", stdout)
	}
	for _, want := range []string{"\nnew context window, and no summary: about ", " tokens → about ",
		"\nthe model asked for it. Left behind: 2 calls and what came of them; the session's file still has all of it\n",
		"\ntool\nnew_context\n", "\n2 messages of yours kept word for word, and the last answer you got\n", "\nits note to itself\n菜单看过了。\n下一步：改 b。"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr has no %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "\x1b[2J") {
		t.Error("the note clears the user's screen")
	}
	if got, want := said(m.Prompts()[4].Input), "有什么？ | 只有鱼。 | 换个新窗口，改 b"; got != want {
		t.Errorf("the model reads %q, want %q", got, want)
	}
	if out, _ := exec0(t, "sessions", "search", "改 b"); strings.Count(out, id) != 1 {
		t.Errorf("sessions search:\n%s", out)
	}
	out, _ := exec0(t, "sessions", "rollback", id)
	if want := "换个新窗口，改 b (went on in a new context window: what was left behind is back)\n"; !strings.Contains(out, want) {
		t.Errorf("sessions rollback:\n%s", out)
	}
	execRun(t, "resume", id, "有什么？")
	if in := m.Prompts()[5].Input; !hasOutputOf(in, "c1") {
		t.Errorf("rolled back, the model reads %q", said(in))
	}
}

// TestExecNewWindowNoFile: nothing has what is left behind, and exec does not say that a file
// does. A long note is not printed to its end.
func TestExecNewWindowNoFile(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`)), modeltest.Calls(modeltest.Call("c2", "new_context", `{"note":"`+strings.Repeat("长", 1_500)+`"}`)), modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	_, stderr := exec0(t, "exec", "-ephemeral", "-enable", "token_budget", "看看，再换个新窗口")
	if want := "\nthe model asked for it. Left behind: 1 call and what came of it\n"; !strings.Contains(stderr, want) {
		t.Errorf("stderr has no %q:\n%s", want, stderr)
	}
	if n := strings.Count(stderr, "长"); n == 0 || n > 1_000 {
		t.Errorf("%d characters of the note", n)
	}
}

func hasOutputOf(items []codexapi.Item, id string) bool {
	for _, it := range items {
		if it.IsToolOutput() && it.CallID == id {
			return true
		}
	}
	return false
}

// TestExecCompactNoSummary: the user starts one. No request goes out, and stdout has nothing.
func TestExecCompactNoSummary(t *testing.T) {
	configHome(t, "", "")
	m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"go.mod"}`)), modeltest.Answer("好。"), modeltest.Answer("改好了。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "看看")
	stdout, stderr := exec0(t, "exec", "compact", "-no-summary", id)
	if stdout != "" || len(m.Prompts()) != 2 {
		t.Errorf("stdout %q, %d requests", stdout, len(m.Prompts()))
	}
	for _, want := range []string{"\nstarts a new context window\n", "\nyou started it. Left behind: 1 call and what came of it; the session's file still has all of it\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr has no %q:\n%s", want, stderr)
		}
	}
	var out, errs bytes.Buffer
	if code := run([]string{"exec", "compact", "-no-summary", id}, &out, &errs); code != 1 || !strings.Contains(errs.String(), "nothing was done yet that a new context window would leave behind") {
		t.Errorf("a second one: exit code %d:\n%s", code, errs.String())
	}
	errs.Reset()
	if code := run([]string{"exec", "compact", "-no-summary", id, "端口"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "-no-summary: there is none for this to be in") {
		t.Errorf("with what to keep: exit code %d:\n%s", code, errs.String())
	}
	errs.Reset()
	if code := run([]string{"exec", "resume", "-no-summary", id, "x"}, &out, &errs); code != 2 {
		t.Errorf("exec resume -no-summary: exit code %d", code)
	}
	execRun(t, "resume", id, "改 b")
	if in := m.Prompts()[2].Input; hasOutputOf(in, "c1") || said(in) != "看看 | 好。 | 改 b" {
		t.Errorf("the model reads %q", said(in))
	}
	if out, _ := exec0(t, "sessions", "rollback", "-turns", "3", id); !strings.Contains(out, "turn 2  (went on in a new context window") {
		t.Errorf("sessions rollback:\n%s", out)
	}
}
