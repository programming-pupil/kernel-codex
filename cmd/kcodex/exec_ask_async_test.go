package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

const (
	whichAsync = `{"title":"删哪几条？","options":["1 和 3","只删 1"]}`
	longAsync  = `{"title":"以后留几天？"}`
)

func asyncCall(id string, questions ...string) codexapi.Item {
	return modeltest.Call(id, requestUserInputAsync, `{"questions":[`+strings.Join(questions, ",")+`]}`)
}

// person is somebody at the terminal kcodex runs on, who reads what it
// prints and types when they like.
type person struct {
	t    *testing.T
	keys io.Writer

	mu      sync.Mutex
	screen  bytes.Buffer
	changed chan struct{}
	exit    chan int
	stdout  bytes.Buffer
}

func (p *person) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.screen.Write(b)
	close(p.changed)
	p.changed = make(chan struct{})
	return len(b), nil
}

// runs has p run kcodex with args.
func runs(t *testing.T, args ...string) *person {
	t.Helper()
	useTerminal(t, true)
	in, keys := io.Pipe()
	saved := stdin
	stdin = in
	p := &person{t: t, keys: keys, changed: make(chan struct{}), exit: make(chan int, 1)}
	t.Cleanup(func() {
		stdin = saved
		_ = keys.Close()
	})
	go func() { p.exit <- run(args, &p.stdout, p) }()
	return p
}

// sees waits for the screen to show s, and returns all there is on it.
func (p *person) sees(s string) string {
	p.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		p.mu.Lock()
		text, changed := p.screen.String(), p.changed
		p.mu.Unlock()
		if strings.Contains(text, s) {
			return text
		}
		select {
		case <-changed:
		case <-deadline:
			p.t.Fatalf("the terminal does not show %q:\n%s", s, text)
		}
	}
}

func (p *person) types(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.keys, s); err != nil {
		p.t.Fatal(err)
	}
}

// ends waits for kcodex to exit with status 0, and returns the screen.
func (p *person) ends() string {
	p.t.Helper()
	select {
	case code := <-p.exit:
		text := p.sees("")
		if code != 0 {
			p.t.Fatalf("exit %d:\n%s", code, text)
		}
		return text
	case <-time.After(10 * time.Second):
		p.t.Fatalf("kcodex does not end:\n%s", p.sees(""))
		return ""
	}
}

// replies are the messages with answers in the last request m had.
func replies(m *modeltest.Model) []string {
	ps := m.Prompts()
	var got []string
	for _, it := range ps[len(ps)-1].Input {
		if it.Role == "user" && strings.HasPrefix(it.Content[0].Text, "<send_user_message_question_reply>") {
			got = append(got, it.Content[0].Text)
		}
	}
	return got
}

func reply(call string, n int, title, answer string) kc.QuestionReply {
	return kc.PostedQuestion{ID: `["request_user_input_async","` + call + `",` + string(rune('0'+n)) + `]`, Title: title}.Reply(answer)
}

func execAt(t *testing.T, m *modeltest.Model) {
	t.Helper()
	useModel(t, m)
	configHome(t, "", "")
	workDir(t)
}

// TestExecAskAsync: the user answers while the model is at work. The
// question is on the screen among the steps; the answer goes into the
// turn, and nothing more is asked at its end.
func TestExecAskAsync(t *testing.T) {
	g := modeltest.NewGate() // never opened: the answer cuts the reply short (Lesson 14)
	m := modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)), modeltest.Answer("写着导出……").Hold(0, g), modeltest.Answer("导出写好了，1 删了。"))
	execAt(t, m)
	p := runs(t, "exec", "-yolo", "-color", "never", "把过期的笔记删掉，再加一个导出")
	g.Wait(t)
	p.types("2\n")
	screen := p.ends()
	want := `question (the model goes on meanwhile)
删哪几条？
  1. 1 和 3
  2. 只删 1
a number, or an answer of your own; Enter alone skips it
→ 只删 1
kcodex
导出写好了，1 删了。
`
	if !strings.Contains(screen, want) {
		t.Errorf("the screen is missing\n%s\n%s", want, screen)
	}
	if strings.Contains(screen, requestUserInputAsync+" {") || strings.Contains(screen, "> ") || strings.Contains(screen, "not answered") {
		t.Errorf("the call is shown too, or the question once more:\n%s", screen)
	}
	if got, want := replies(m), []string{kc.ReplyMessage(reply("c1", 0, "删哪几条？", "只删 1"))}; !slices.Equal(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
}

// TestExecAskAsyncAfterTheTurn: the turn is over, and exec waits: each
// question once more, how long there is, and one more turn for all the
// answers. stdout gets the last turn's answer.
func TestExecAskAsyncAfterTheTurn(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync, longAsync)), modeltest.Answer("导出写好了，没删。"), modeltest.Answer("1 删了，以后留 30 天。"))
	execAt(t, m)
	p := runs(t, "exec", "-yolo", "-color", "never", "把过期的笔记删掉，再加一个导出")
	p.sees("> ")
	p.types("2\n")
	p.sees("以后留几天？\nan answer; Enter alone")
	p.types("30 天\n")
	screen := p.ends()
	want := regexp.MustCompile(`question, 1 more after it \(the model goes on meanwhile\)
删哪几条？
  1. 1 和 3
  2. 只删 1
a number, or an answer of your own; Enter alone skips it
kcodex
导出写好了，没删。
question, 1 more after it
删哪几条？
  1. 1 和 3
  2. 只删 1
a number, or an answer of your own; Enter alone skips it \((2m0s|1m5\ds) left\)
> → 只删 1
question
以后留几天？
an answer; Enter alone skips it \((2m0s|1m5\ds) left\)
> → 30 天
kcodex
1 删了，以后留 30 天。
`)
	if !want.MatchString(screen) {
		t.Errorf("the screen does not match\n%s\n%s", want, screen)
	}
	if got, want := replies(m), []string{kc.ReplyMessage(reply("c1", 0, "删哪几条？", "只删 1"), reply("c1", 1, "以后留几天？", "30 天"))}; !slices.Equal(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
}

// TestExecAskAsyncResumed: nobody answers in time. exec ends, and says how
// to be asked again; exec resume does ask, with no prompt, and the answer
// is the first thing the model hears. Once it is answered, or something
// else has been said, there is nothing to ask.
func TestExecAskAsyncResumed(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)), modeltest.Answer("没删，等你定。"), modeltest.Answer("1 删了。"))
	execAt(t, m)
	p := runs(t, "exec", "-yolo", "-color", "never", "-ask-wait", "20ms", "把过期的笔记删掉")
	screen := p.ends()
	found := regexp.MustCompile(`\nno answer in time\n1 question not answered: kcodex exec resume -yolo (\S+) asks again\n`).FindStringSubmatch(screen)
	if found == nil {
		t.Fatalf("exec does not say what is left:\n%s", screen)
	}
	id := found[1]

	atTerminal(t, "") // an empty stdin, and
	useTerminal(t, false)
	var stderr bytes.Buffer
	if code := run([]string{"exec", "resume", "-yolo", id}, io.Discard, &stderr); code != 2 || !strings.Contains(stderr.String(), "the session has 1 question not answered: at a terminal, kcodex asks again; or give a prompt\n") {
		t.Errorf("not at a terminal: exit %d\n%s", code, stderr.String())
	}

	p = runs(t, "exec", "resume", "-yolo", "-color", "never", id)
	screen = p.sees("> ")
	if !strings.Contains(screen, "--------\n1 question of the model's not answered yet\nquestion\n删哪几条？\n  1. 1 和 3\n") {
		t.Errorf("asked again:\n%s", screen)
	}
	p.types("只删 1，先备份\n")
	screen = p.ends()
	if got, want := replies(m), []string{kc.ReplyMessage(reply("c1", 0, "删哪几条？", "只删 1，先备份"))}; !slices.Equal(got, want) || strings.Contains(screen, "not answered: ") {
		t.Errorf("the model reads %q, want %q\n%s", got, want, screen)
	}

	stderr.Reset()
	if code := run([]string{"exec", "resume", "-yolo", id}, io.Discard, &stderr); code != 2 || strings.Contains(stderr.String(), "not answered") {
		t.Errorf("nothing left to ask: exit %d\n%s", code, stderr.String())
	}
}

// TestExecAskAsyncSuspended: a turn suspended with a question open goes on
// (Lesson 40), and the question is asked again beside it.
func TestExecAskAsyncSuspended(t *testing.T) {
	useModel(t, modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync)), modeltest.Answer("没删，等你定。")))
	home := configHome(t, "", "")
	workDir(t)
	runs(t, "exec", "-yolo", "-ask-wait", "1ms", "把过期的笔记删掉").ends()
	paths, err := filepath.Glob(filepath.Join(home, rollout.SubDir, "*", "*", "*", "*.jsonl"))
	if err != nil || len(paths) != 1 {
		t.Fatalf("sessions: %v, %v", paths, err)
	}
	b, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	head, _, _ := strings.Cut(string(b), `{\"accepted\":true}`) // what a SIGTERM right after the call leaves
	end := len(head) + strings.Index(string(b[len(head):]), "\n") + 1
	if err := os.WriteFile(paths[0], b[:end], 0o600); err != nil {
		t.Fatal(err)
	}
	id := rollout.IDFromPath(paths[0])
	if err := rollout.SaveSuspended(filepath.Join(home, rollout.SuspendedSubDir), rollout.Suspended{ThreadID: id, TurnID: "1"}); err != nil {
		t.Fatal(err)
	}

	g := modeltest.NewGate() // never opened: the answer cuts the reply short
	m := modeltest.New(t, modeltest.Answer("写着导出……").Hold(0, g), modeltest.Answer("1 删了。"))
	useModel(t, m)
	p := runs(t, "exec", "resume", "-yolo", "-color", "never", id)
	if screen := p.sees("Enter alone skips it\n"); !strings.Contains(screen, "turn 1, suspended, goes on\nquestion (the model goes on meanwhile)\n删哪几条？\n") {
		t.Errorf("going on:\n%s", screen)
	}
	g.Wait(t)
	p.types("2\n")
	p.ends()
	if got, want := replies(m), []string{kc.ReplyMessage(reply("c1", 0, "删哪几条？", "只删 1"))}; !slices.Equal(got, want) {
		t.Errorf("the model reads %q, want %q", got, want)
	}
}

// TestExecAskAsyncSkipped: Enter alone, and the end of the input, are no
// answer, and no turn is run for them.
func TestExecAskAsyncSkipped(t *testing.T) {
	for name, skip := range map[string]func(p *person){
		"Enter": func(p *person) {
			p.types("\n")
			p.sees("以后留几天？")
			p.types(" \n")
		},
		"Ctrl+D": func(p *person) { _ = p.keys.(io.Closer).Close() },
	} {
		m := modeltest.New(t, modeltest.Calls(asyncCall("c1", whichAsync, longAsync)), modeltest.Answer("没删，等你定。"))
		execAt(t, m)
		p := runs(t, "exec", "-yolo", "-color", "never", "-ephemeral", "把过期的笔记删掉")
		p.sees("> ")
		skip(p)
		if screen := p.ends(); !strings.Contains(screen, "→ (skipped)") || !strings.HasSuffix(strings.Split(screen, "cost: ")[0], "2 questions not answered\n") {
			t.Errorf("%s:\n%s", name, screen)
		}
	}
}

// TestExecAskAsyncOffered: a model gets the way to ask its catalog entry
// says, under the conditions of the other one (TestExecAskOffered). The
// header names the tools the model has.
func TestExecAskAsyncOffered(t *testing.T) {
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
	} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		execAt(t, m)
		atTerminal(t, "")
		useTerminal(t, tt.terminal)
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"exec", "-color", "never"}, tt.args...), "你好"), &stdout, &stderr); code != 0 {
			t.Fatalf("%s: exit code = %d, stderr: %s", tt.name, code, stderr.String())
		}
		has := func(name string) bool {
			return slices.ContainsFunc(m.Prompts()[0].Tools, func(s codexapi.Tool) bool { return s.Name == name })
		}
		if has(requestUserInputAsync) != tt.want || has(requestUserInput) {
			t.Errorf("%s: %s: %v, want %v; %s: %v, want none", tt.name, requestUserInputAsync, has(requestUserInputAsync), tt.want, requestUserInput, has(requestUserInput))
		}
		_, header, _ := strings.Cut(stderr.String(), "\ntools: ")
		header, _, _ = strings.Cut(header, "\n")
		if names := strings.Split(header, ", "); slices.Contains(names, requestUserInputAsync) != tt.want || slices.Contains(names, requestUserInput) {
			t.Errorf("%s: the header says %q", tt.name, header)
		}
		stdout.Reset()
		if code := run(append([]string{"debug", "tools"}, tt.args...), &stdout, &stderr); code != 0 || strings.Contains(stdout.String(), "\n"+requestUserInputAsync+" (") != tt.want {
			t.Errorf("%s: debug tools: %d, want %v\n%s", tt.name, code, tt.want, stdout.String())
		}
	}
}

// TestExecDiffOfTwoTurns: the turn of an answer changes the file the first
// turn made. -diff has both, in order: git apply takes them so. The turn
// between, which changed nothing, does not write the first's again.
func TestExecDiffOfTwoTurns(t *testing.T) {
	patch := func(id, body string) codexapi.Item {
		return modeltest.CustomCall(id, "apply_patch", "*** Begin Patch\n"+body+"*** End Patch\n")
	}
	m := modeltest.New(t,
		modeltest.Calls(patch("p1", "*** Add File: a.txt\n+一\n"), asyncCall("c1", longAsync)), modeltest.Answer("留几天？"),
		modeltest.Calls(asyncCall("c2", whichAsync)), modeltest.Answer("记下了。删哪几条？"),
		modeltest.Calls(patch("p2", "*** Update File: a.txt\n-一\n+二\n")), modeltest.Answer("好。"))
	execAt(t, m)
	file := filepath.Join(t.TempDir(), "turn.diff")
	p := runs(t, "exec", "-yolo", "-diff", file, "写")
	p.sees("> ")
	p.types("30 天\n")
	p.sees("记下了。删哪几条？")
	p.types("2\n")
	p.ends()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if parts := strings.Split(string(b), "diff --git "); len(parts) != 3 || !strings.Contains(parts[1], "\n+一\n") || !strings.Contains(parts[2], "\n-一\n+二\n") {
		t.Errorf("-diff wrote\n%s", b)
	}
}

// TestAskerStandsAside: a question the turn waits for comes while one it
// does not wait for is on the screen. The next line is for the one that
// holds the turn up; then the other is shown again, and has its answer.
func TestAskerStandsAside(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, keys := io.Pipe()
		var w bytes.Buffer
		steered := make(chan string, 1)
		a := &execAsker{term: newTerminal(in), p: &execPrinter{w: &w}}
		a.posted.steer = func(_ context.Context, text string) error {
			steered <- text
			return nil
		}
		types := func(s string) {
			synctest.Wait()
			_, _ = io.WriteString(keys, s)
			synctest.Wait()
		}
		a.post([]kc.PostedQuestion{{ID: "x", Title: "以后留几天？"}})
		synctest.Wait()
		got := make(chan kc.Answers, 1)
		go func() {
			answers, _ := a.ask(t.Context(), kc.AskRequest{Questions: []kc.Question{{ID: "sure", Question: "真删？"}}})
			got <- answers
		}()
		types("真删\n")
		if answers := <-got; !slices.Equal(answers["sure"], []string{"真删"}) || len(steered) != 0 {
			t.Fatalf("the turn's question has %v; %d steered", answers, len(steered))
		}
		types("30 天\n")
		if text := <-steered; text != kc.ReplyMessage(kc.PostedQuestion{ID: "x", Title: "以后留几天？"}.Reply("30 天")) {
			t.Errorf("steered %q", text)
		}
		if n := strings.Count(w.String(), "以后留几天？"); n != 2 {
			t.Errorf("the question is shown %d times, want 2:\n%s", n, w.String())
		}
		if left := a.close(); left != 0 {
			t.Errorf("%d left", left)
		}
		_ = keys.Close()
	})
}
