package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/excerpt"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 109: kcodex exec handoff and exec -from.

const handed = "## The user said\n1、2\n## Found out\n九月的在 `out/09.csv`"

// names are the marks a request has, and what the user said in it.
func names(items []codexapi.Item) (all []string) {
	for _, it := range items {
		switch {
		case it.IsContextOutput():
			all = append(all, it.Name)
		case it.Role == "user":
			text := it.Content[0].Text
			if m := regexp.MustCompile(`^<([a-z_]+)>`).FindStringSubmatch(text); m != nil {
				text = m[1]
			}
			if text != "environment_context" {
				all = append(all, text)
			}
		}
	}
	return all
}

// A draft in a file, changed by hand, and a new session that starts with it: in its header, in
// the list, and in what the model reads.
func TestExecHandoff(t *testing.T) {
	configHome(t, "", "")
	was := stdin
	t.Cleanup(func() { stdin = was })
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer(handed), modeltest.Answer("十月也好了。"), modeltest.Answer("接着。"), modeltest.Answer(handed), modeltest.Answer("管道来的。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "对九月的账\n\n只用自带库\n\n群里先别发")
	file := filepath.Join(t.TempDir(), "next.md")
	stdout, stderr := exec0(t, "exec", "handoff", "-o", file, id, "对十月的", "账")
	if stdout != "" {
		t.Errorf("stdout %q", stdout)
	}
	for _, want := range []string{"hands off, for this job:\nnext\n对十月的 账\n", "3 paragraphs of yours in it: the model picks what the job needs",
		"handed off: 2 of the 3 paragraphs of yours still hold, word for word; the others are in the draft too, set aside; 0 files changed there\n",
		"the notes name a file that is not there: out/09.csv\n", "kcodex exec -from " + file + "\n"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr has no %q:\n%s", want, stderr)
		}
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(file); info.Mode().Perm() != 0o600 {
		t.Errorf("the draft is %v", info.Mode())
	}
	draft := strings.Replace(string(b), "- 对九月的账\n", "- 群里先别发\n", 1)
	if err := os.WriteFile(file, []byte(draft), 0o600); err != nil {
		t.Fatal(err)
	}
	// Not over it, and before anything is asked.
	var out, errs bytes.Buffer
	if code := run([]string{"exec", "handoff", "-o", file, id, "x"}, &out, &errs); code != 2 || !strings.Contains(errs.String(), "is there already") {
		t.Errorf("onto a draft: %d, %s", code, errs.String())
	}

	stdout, stderr = exec0(t, "exec", "-from", file)
	if stdout != "十月也好了。\n" || !strings.Contains(stderr, "opened from: "+id+"\n") || !strings.Contains(stderr, "user\n对十月的 账\n") {
		t.Errorf("stdout %q, stderr\n%s", stdout, stderr)
	}
	in := m.Prompts()[2].Input
	if got, want := names(in), []string{"handed_off_session", "said_before", "handoff_notes", "对十月的 账"}; !slices.Equal(got, want) {
		t.Errorf("the new session starts with %q, want %q", got, want)
	}
	if text := in[len(in)-3].Content[0].Text; !strings.Contains(text, "\n- 群里先别发\n- 只用自带库\n") {
		t.Errorf("it is told\n%s", text)
	}
	list, _ := exec0(t, "sessions", "list", "-from", id)
	next := regexp.MustCompile(`(?m)^([0-9a-f-]{36}) .* 对十月的 账\n    opened from ` + id + "$").FindStringSubmatch(list)
	if next == nil || strings.Count(list, "\n") != 2 {
		t.Fatalf("sessions list -from:\n%s", list)
	}
	if out, _ := exec0(t, "sessions", "usage", "-requests", id); strings.Count(out, "handoff") != 1 {
		t.Errorf("sessions usage:\n%s", out)
	}
	if out, _ := exec0(t, "sessions", "rollback", id); !strings.Contains(out, "turn 2  (handed off") {
		t.Errorf("sessions rollback:\n%s", out)
	}

	// The first is gone, and the second goes on.
	exec0(t, "sessions", "delete", "-force", id)
	if _, stderr = exec0(t, "exec", "resume", next[1], "接着"); !strings.Contains(stderr, "opened from: "+id+"\n") {
		t.Errorf("resumed:\n%s", stderr)
	}
	if got := names(m.Prompts()[3].Input); len(got) != 5 || got[4] != "接着" {
		t.Errorf("resumed, the model reads %q", got)
	}

	// Without a file between the two: nobody read it.
	draft, _ = exec0(t, "exec", "handoff", next[1], "对十一月的账")
	in5 := m.Prompts()[4].Input
	if text := in5[len(in5)-1].Content[0].Text; !strings.Contains(text, "1. 群里先别发\n2. 只用自带库\n3. 对十月的 账\n4. 接着\n") {
		t.Errorf("the second hand-off asks\n%s", text)
	}
	stdin = strings.NewReader(draft)
	if stdout, _ := exec0(t, "exec", "-from", "-"); stdout != "管道来的。\n" {
		t.Errorf("stdout %q", stdout)
	}
}

// It is paid for: if it cannot go where it should, it comes out all the same.
func TestExecHandoffNowhereToWrite(t *testing.T) {
	configHome(t, "", "")
	useModel(t, modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer(handed)))
	workDir(t)
	id, _ := execRun(t, "对九月的账\n\n只用自带库")
	var out, errs bytes.Buffer
	file := filepath.Join(t.TempDir(), "gone", "next.md")
	if code := run([]string{"exec", "handoff", "-o", file, id, "对十月的账"}, &out, &errs); code == 0 || !strings.Contains(out.String(), "\n## Job\n\n对十月的账\n") || !strings.Contains(errs.String(), "no such file") {
		t.Errorf("exit code %d, stdout\n%s\nstderr\n%s", code, out.String(), errs.String())
	}
	// Somebody made it since kcodex looked.
	file = filepath.Join(t.TempDir(), "next.md")
	if err := errors.Join(os.WriteFile(file, []byte("mine"), 0o600), writeDraft(file, "x")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("onto a file: %v", err)
	}
	if b, _ := os.ReadFile(file); string(b) != "mine" {
		t.Errorf("it is %q now", b)
	}
}

// What was pasted there still holds, and is copied, all of it: too much for a session to start
// with. It is said when the draft is there to be shortened, and again by who would start it.
func TestExecHandoffTooLong(t *testing.T) {
	configHome(t, "model_context_window = 32000\n", "") // a quarter of what is for the input is less than MostTokens
	m := modeltest.New(t, modeltest.Answer("好。"), modeltest.Answer("## The user said\n1\n"), modeltest.Answer("好。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, strings.Repeat("2027-01-01 08:00 一行日志\n", 1000))
	file := filepath.Join(t.TempDir(), "next.md")
	const says = " tokens long, and 7600 is the most a session starts with: shorten it"
	if _, stderr := exec0(t, "exec", "handoff", "-o", file, id, "下一件"); !strings.Contains(stderr, says) || !strings.Contains(stderr, "kcodex exec -from "+file+"\n") {
		t.Errorf("stderr\n%s", excerpt.Middle(stderr, excerpt.InTokens(500)))
	}
	var out, errs bytes.Buffer
	if code := run([]string{"exec", "-from", file}, &out, &errs); code == 0 || !strings.Contains(errs.String(), says) {
		t.Errorf("started all the same: %d, %s", code, excerpt.Middle(errs.String(), excerpt.InTokens(500)))
	}
	draft, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	short := strings.Replace(string(draft), "  2027-01-01 08:00 一行日志\n", "", 900)
	if err := os.WriteFile(file, []byte(short), 0o600); err != nil {
		t.Fatal(err)
	}
	if stdout, _ := exec0(t, "exec", "-from", file); stdout != "好。\n" {
		t.Errorf("shortened: %q", stdout)
	}
}

func TestExecHandoffRefused(t *testing.T) {
	configHome(t, "", "")
	was := stdin
	t.Cleanup(func() { stdin = was })
	useModel(t, modeltest.New(t, modeltest.Answer("好。"), modeltest.Fail(&codexapi.APIError{StatusCode: 401, Message: "bad key"})))
	workDir(t)
	id, _ := execRun(t, "在吗")
	other := filepath.Join(t.TempDir(), "README.md")
	if err := os.WriteFile(other, []byte("# 店\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args  []string
		stdin string
		code  int
		want  string
	}{
		{[]string{"exec", "handoff", id}, "", 2, "say what is to be done next"},
		{[]string{"exec", "handoff", "-i", "a.png", id, "x"}, "", 2, "exec handoff: -i: "},
		{[]string{"exec", "handoff", "-last", "x"}, "", 1, "nothing was handed off, and the conversation is as it was"},
		{[]string{"exec", "-from", other}, "", 2, "this is no hand-off"},
		{[]string{"exec", "-from", other + "x"}, "", 2, "no such file"},
		{[]string{"exec", "-from", other, "x"}, "", 2, "write it there"},
		{[]string{"exec", "-from", "-"}, " \n", 2, "no hand-off was written"},
		{[]string{"exec", "-from", "-"}, "## Job\n\nx\n\n## Notes of the model that handed off\n" + strings.Repeat("字", 20_000), 1, "tokens long"},
		{[]string{"exec", "resume", "-from", other, id}, "", 2, "not defined"},
	} {
		stdin = strings.NewReader(c.stdin)
		var out, errs bytes.Buffer
		if code := run(c.args, &out, &errs); code != c.code || !strings.Contains(errs.String(), c.want) || out.Len() != 0 {
			t.Errorf("%q: exit code %d, stdout %q, stderr\n%.600s\nwant %d and %q", c.args, code, out.String(), errs.String(), c.code, c.want)
		}
	}
}
