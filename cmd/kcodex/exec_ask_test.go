package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

const whichNotes = `{"id":"which","header":"范围","question":"删哪几条？","options":[` +
	`{"label":"1 和 3（推荐）","description":"都过了日子"},{"label":"只删 1","description":"季度总结还留着"}]}`

const howLong = `{"id":"keep","header":"保留","question":"以后留几天？","options":[{"label":"30 天","description":""},{"label":"90 天","description":""}]}`

func askCall(id string, questions ...string) codexapi.Item {
	return modeltest.Call(id, "request_user_input", `{"questions":[`+strings.Join(questions, ",")+`]}`)
}

// atTerminal has kcodex take its streams for a terminal, on which the user
// types typed.
func atTerminal(t *testing.T, typed string) {
	t.Helper()
	useTerminal(t, true)
	saved := stdin
	stdin = strings.NewReader(typed)
	t.Cleanup(func() { stdin = saved })
}

// firstOutput is the first result of a call the model read.
func firstOutput(m *modeltest.Model) string {
	for _, p := range m.Prompts() {
		for _, it := range p.Input {
			if it.IsToolOutput() {
				return it.Output
			}
		}
	}
	return ""
}

func TestPick(t *testing.T) {
	q := kc.Question{Options: []kc.QuestionOption{{Label: "30 天"}, {Label: "90 天"}}}
	for line, want := range map[string]string{
		"1\n": "30 天", " 2 \r\n": "90 天", "\n": "", "": "", "0": "0", "3": "3", "-1": "-1",
		"3 月以前的\n": "3 月以前的", "都删，但先备份\n": "都删，但先备份",
	} {
		if got := pick(q, line); got != want {
			t.Errorf("pick(%q) = %q, want %q", line, got, want)
		}
	}
}

// TestExecAsk: two questions in one call. The user sees them one by one,
// answers one with a number and one in their own words, and sees how each
// was taken; the model reads both, by id.
func TestExecAsk(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(askCall("call_1", whichNotes, howLong)), modeltest.Answer("删了 1。"))
	useModel(t, m)
	configHome(t, "", "")
	workDir(t)
	atTerminal(t, "2\n3 个月\n")
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "-color", "never", "-ask-wait", "0", "把过期的笔记删掉"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `question 1 of 2
删哪几条？
  1. 1 和 3（推荐）  都过了日子
  2. 只删 1  季度总结还留着
a number, or an answer of your own; Enter alone skips it
> → 只删 1
question 2 of 2
以后留几天？
  1. 30 天
  2. 90 天
a number, or an answer of your own; Enter alone skips it
> → 3 个月
kcodex
删了 1。
`
	if !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing\n%s\n%s", want, stderr.String())
	}
	if strings.Contains(stderr.String(), requestUserInput+" {") {
		t.Errorf("the call is shown too, not only what it asks:\n%s", stderr.String())
	}
	if out := firstOutput(m); out != `{"answers":{"keep":{"answers":["3 个月"]},"which":{"answers":["只删 1"]}}}` {
		t.Errorf("the model reads %s", out)
	}
}

// TestExecAskSkipped: Enter alone skips one question, the end of the input
// (Ctrl+D) all that are left; a last line counts without its end.
func TestExecAskSkipped(t *testing.T) {
	for typed, want := range map[string]string{
		"\n2\n": `{"answers":{"keep":{"answers":["90 天"]},"which":{"answers":[]}}}`,
		"\n2":   `{"answers":{"keep":{"answers":["90 天"]},"which":{"answers":[]}}}`,
		"1\n":   `{"answers":{"keep":{"answers":[]},"which":{"answers":["1 和 3（推荐）"]}}}`,
		"":      "The question was closed without an answer. Go on with what does not depend on the answer; do nothing that cannot be undone on a guess.",
	} {
		m := modeltest.New(t, modeltest.Calls(askCall("call_1", whichNotes, howLong)), modeltest.Answer("好。"))
		useModel(t, m)
		configHome(t, "", "")
		workDir(t)
		atTerminal(t, typed)
		var stderr bytes.Buffer
		if code := run([]string{"exec", "-yolo", "把过期的笔记删掉"}, io.Discard, &stderr); code != 0 {
			t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
		}
		if out := firstOutput(m); out != want || !strings.Contains(stderr.String(), "→ (skipped)") {
			t.Errorf("typed %q: the model reads\n%s\nwant\n%s\nstderr:\n%s", typed, out, want, stderr.String())
		}
	}
}

// TestExecAskOffered: the model gets request_user_input only where it has
// a use for it and somebody can answer: with a shell, at a terminal, the
// config not against it. kcodex debug tools says the same.
func TestExecAskOffered(t *testing.T) {
	for _, tt := range []struct {
		name     string
		args     []string
		terminal bool
		want     bool
	}{
		{"a shell, a terminal", []string{"-yolo"}, true, true},
		{"no terminal", []string{"-yolo"}, false, false},
		{"commands the user is asked about", nil, true, true}, // Lesson 110
		{"no shell", []string{"-c", "approval_policy=never"}, true, false},
		{"the config says no", []string{"-yolo", "-c", "tools.experimental_request_user_input.enabled=false"}, true, false},
		{"the config says yes", []string{"-yolo", "-c", "tools.experimental_request_user_input.enabled=true"}, true, true},
		{"yes, and no terminal", []string{"-yolo", "-c", "tools.experimental_request_user_input.enabled=true"}, false, false},
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		useModel(t, m)
		configHome(t, "", "")
		workDir(t)
		atTerminal(t, "")
		useTerminal(t, tt.terminal)
		tt.args = append(tt.args, "-c", "model=gpt-5.6-sol") // its catalog entry lists no way to ask without waiting (Lesson 62)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec"}, tt.args...), "你好"), &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit code = %d, stderr: %s", tt.name, code, stderr.String())
		}
		got := slices.ContainsFunc(m.Prompts()[0].Tools, func(s codexapi.Tool) bool { return s.Name == requestUserInput })
		if got != tt.want {
			t.Errorf("%s: the model gets %s: %v, want %v", tt.name, requestUserInput, got, tt.want)
		}
		stdout.Reset()
		if code := run(append([]string{"debug", "tools"}, tt.args...), &stdout, &stderr); code != 0 || strings.Contains(stdout.String(), "\n"+requestUserInput+" (") != tt.want {
			t.Errorf("%s: debug tools: %d, want %v\n%s", tt.name, code, tt.want, stdout.String())
		}
	}
}

// TestExecAskWaitFlag: a time below zero is a mistake, said before
// anything is sent.
func TestExecAskWaitFlag(t *testing.T) {
	useModel(t, modeltest.New(t))
	var stderr bytes.Buffer
	if code := run([]string{"exec", "-ask-wait", "-1s", "你好"}, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "-ask-wait -1s: want a time") {
		t.Errorf("exit code %d, stderr: %s", code, stderr.String())
	}
}

// TestQuestionOneLine: what the model writes cannot move the cursor, to
// hide what the user agrees to.
func TestQuestionOneLine(t *testing.T) {
	var w bytes.Buffer
	p := &execPrinter{w: &w}
	p.question(t.Context(), kc.Question{Question: "清空缓存？\x1b[2K\r", Options: []kc.QuestionOption{{Label: "好\n  2. 不"}}}, 1, 1)
	if s := w.String(); strings.ContainsAny(s, "\x1b\r") || !strings.Contains(s, "\n  1. 好   2. 不\n") {
		t.Errorf("printed %q", s)
	}
}

// TestExecAskRefused: a call that asks nothing that can be shown is a call
// that failed, like any other.
func TestExecAskRefused(t *testing.T) {
	useModel(t, modeltest.New(t, modeltest.Calls(askCall("call_1")), modeltest.Answer("好。")))
	configHome(t, "", "")
	workDir(t)
	atTerminal(t, "")
	var stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "-color", "never", "你好"}, io.Discard, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if s := stderr.String(); !strings.Contains(s, "tool\nrequest_user_input {\"questions\":[]}\n failed in ") || strings.Contains(s, "question\n") {
		t.Errorf("stderr:\n%s", s)
	}
}

// TestTerminalLateLine: the question whose line was being read is gone. The
// read is not, and brings the line in for the question asked since, or for
// nobody.
func TestTerminalLateLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, keys := io.Pipe()
		term := newTerminal(in)
		gone := func() {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			if s, err := term.line(ctx); !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("nobody typed: line returned %q, %v", s, err)
			}
		}
		types := func(s string) {
			_, _ = io.WriteString(keys, s)
			synctest.Wait()
		}

		gone()
		time.AfterFunc(time.Second, func() { types("给新的\n") })
		if s, err := term.line(t.Context()); s != "给新的\n" || err != nil {
			t.Errorf("the question asked since gets %q, %v", s, err)
		}

		gone()
		types("太晚了\n")
		time.AfterFunc(time.Second, func() { types("再问的\n") })
		if s, err := term.line(t.Context()); s != "再问的\n" || err != nil {
			t.Errorf("a line typed when nothing was asked: the next question gets %q, %v", s, err)
		}
		_ = keys.Close()
	})
}

// slowScreen takes a second for each write.
type slowScreen struct{ bytes.Buffer }

func (s *slowScreen) Write(p []byte) (int, error) {
	time.Sleep(time.Second)
	return s.Buffer.Write(p)
}

// TestAskerClose: the turn was stopped at a question. By the time close
// returns, the line the user did not end is ended, and no question comes
// after it.
func TestAskerClose(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, keys := io.Pipe()
		w := &slowScreen{}
		a := &execAsker{term: newTerminal(in), p: &execPrinter{w: w}}
		ctx, cancel := context.WithCancel(t.Context())
		r := kc.AskRequest{Questions: []kc.Question{{ID: "sure", Question: "真删？"}}}
		go func() { _, _ = a.ask(ctx, r) }()
		time.Sleep(time.Minute)
		cancel()
		synctest.Wait()
		a.close()
		shown := w.String()
		if !strings.HasSuffix(shown, "\n> \n") {
			t.Errorf("printed %q", shown)
		}
		if _, err := a.ask(t.Context(), r); !errors.Is(err, context.Canceled) || w.String() != shown {
			t.Errorf("asked after the end: %v, %q", err, w.String())
		}
		_ = keys.Close()
	})
}

// TestExecPrinterTwo: an event of the turn comes while a question is being
// printed: each is printed whole. Run with -race.
func TestExecPrinterTwo(t *testing.T) {
	var w bytes.Buffer
	p := &execPrinter{w: &w}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			p.question(t.Context(), kc.Question{Question: "真删？", Options: []kc.QuestionOption{{Label: "删"}}}, 1, 1)
		})
		wg.Go(func() { p.print(engine.Warning{Message: "小心"}) })
	}
	wg.Wait()
	if n := strings.Count(w.String(), "question\n真删？\n  1. 删\na number, or an answer of your own; Enter alone skips it\n> "); n != 20 {
		t.Errorf("%d of 20 questions are whole:\n%s", n, w.String())
	}
}
