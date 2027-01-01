package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 110: kcodex exec asks before a command runs.

func shellCall(id, cmd, why string) codexapi.Item {
	b, _ := json.Marshal(map[string]string{"cmd": cmd, "justification": why})
	return modeltest.Call(id, "exec_command", string(b))
}

// approving runs kcodex exec at a terminal on which the user types typed. It
// returns what the terminal shows below the header, and what is in the working
// directory then.
func approving(t *testing.T, m *modeltest.Model, typed string, args ...string) (code int, screen string, files []string) {
	t.Helper()
	useModel(t, m)
	configHome(t, "", "")
	workDir(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	atTerminal(t, typed)
	var stderr bytes.Buffer
	code = run(append(append([]string{"exec", "-color", "never", "-ask-wait", "0", "-disable", "read_only_commands"}, args...), "做吧"), io.Discard, &stderr)
	es, _ := os.ReadDir(dir)
	for _, e := range es {
		if e.Type().IsRegular() && e.Name() != "go.mod" { // workDir's
			files = append(files, e.Name())
		}
	}
	_, screen, _ = strings.Cut(stderr.String(), "\n--------\nuser\n做吧\n")
	return code, strings.ReplaceAll(screen, dir, "/w"), files
}

// TestExecApprove: the user sees the whole command, where it runs, and why, in
// the model's words; says yes, no with a word to it, and yes from now on; the
// same command then runs with no question.
func TestExecApprove(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", "先建一个")), modeltest.Calls(shellCall("c2", "touch b.txt", "")),
		modeltest.Calls(shellCall("c3", "touch c.txt", "")), modeltest.Calls(shellCall("c4", "touch c.txt", "")), modeltest.Answer("好了。"))
	code, screen, files := approving(t, m, "y\nn, 叫 c.txt\na\n")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, screen)
	}
	const keys = "y yes, this once\na yes, and each time it is this command, here, until kcodex ends\np yes, and whatever begins so, in this project, from now on\nn no (n and a few words: the model reads them) · q no, and stop\n> "
	want := []string{
		"may this command run?\n│ touch a.txt\nin /w, with ", "\nthe model says: 先建一个\np is for this project, from now on, and lets run whatever begins with\n  touch    so touch docs/note.txt too, but not rm a.txt\n" + keys + "→ yes\n succeeded in ",
		"may this command run?\n│ touch b.txt\nin /w, with ", keys + "→ no: 叫 c.txt\n did not run\n",
		"may this command run?\n│ touch c.txt\nin /w, with ", keys + "→ yes, each time\n succeeded in ",
		"you agreed to this one before:\ntool\nexec_command {", " succeeded in ",
	}
	rest := screen
	for _, w := range want {
		_, after, ok := strings.Cut(rest, w)
		if !ok {
			t.Fatalf("the terminal does not show, in order, %q:\n%s", w, screen)
		}
		rest = after
	}
	if n := strings.Count(screen, "may this command run?"); n != 3 || strings.Count(screen, "exec_command {") != 1 {
		t.Errorf("asked %d times:\n%s", n, screen)
	}
	if !slices.Equal(files, []string{"a.txt", "c.txt"}) {
		t.Errorf("there are %v", files)
	}
	if out := firstOutput(m); !strings.Contains(out, "exited with code 0") {
		t.Errorf("the model reads %q", out)
	}
}

// TestExecApproveStop: q stops the turn, and what comes behind it does not run.
func TestExecApproveStop(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", ""), shellCall("c2", "touch b.txt", "")))
	code, screen, files := approving(t, m, "q\ny\ny\n")
	if code != 1 || !strings.Contains(screen, "→ no, stop\nturn interrupted\n") || strings.Contains(screen, "touch b.txt") || len(files) > 0 {
		t.Errorf("exit %d, files %v:\n%s", code, files, screen)
	}
}

// TestExecApproveNoAnswer: the terminal's input is at its end. Nothing runs, and
// the model reads that nobody is there.
func TestExecApproveNoAnswer(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", "")), modeltest.Answer("要你来跑：touch a.txt"))
	code, screen, files := approving(t, m, "")
	if code != 0 || len(files) > 0 || !strings.Contains(screen, "warning: Config.Approve: the terminal's input is at its end, and nobody can answer: the call does not run\n did not run\n") {
		t.Errorf("exit %d, files %v:\n%s", code, files, screen)
	}
	if out := firstOutput(m); !strings.Contains(out, "nobody is here to give it") {
		t.Errorf("the model reads %q", out)
	}
}

// TestExecApproveOffered: what the model gets to change things with, and what
// the header says of who is asked. Since Lesson 111 a command that only looks runs in a
// session in which nobody can be asked too; with the feature off all is as before it.
func TestExecApproveOffered(t *testing.T) {
	const asks, nobody = "\napprovals: you are asked before a command runs, a file is changed, or something is typed at a program\n", "\napprovals: nobody is asked (-yolo)\n"
	const asksMore, looks = "\napprovals: you are asked before a command runs that may change something, a file is changed, or something is typed at a program\n",
		"\napprovals: nobody is asked: a command runs if all it does is look, and no other\n"
	for _, tt := range []struct {
		name     string
		args     []string
		admin    string
		terminal bool
		shell    bool
		header   string // "": no word of it
		fails    string
	}{
		{"at a terminal", nil, "", true, true, asks, ""},
		{"in a pipe", nil, "", false, false, "", ""},
		{"what it asks goes to a file", nil, "", true, false, "", ""},
		{"-yolo", []string{"-yolo"}, "", true, true, nobody, ""},
		{"-yolo in a pipe", []string{"-yolo"}, "", false, true, nobody, ""},
		{"never", []string{"-c", "approval_policy=never"}, "", true, false, "", ""},
		{"-yolo, never", []string{"-yolo", "-c", "approval_policy=never"}, "", true, true, nobody, ""},
		{"untrusted", []string{"-c", "approval_policy=untrusted"}, "", true, true, asks, ""},
		{"the admin says never", nil, `allowed_approval_policies = ["never"]`, true, false, "", ""},
		{"the admin has a list", []string{"-yolo"}, `allowed_approval_policies = ["on-request", "never"]`, true, false, "",
			"kcodex: -yolo: with it no approval policy holds, and the requirements say which may (allowed_approval_policies, "},
	} {
		offering(t, tt.name, append([]string{"-disable", "read_only_commands"}, tt.args...), tt.admin, tt.terminal, tt.shell, tt.header == asks, tt.header, tt.fails)
		header := tt.header
		switch header {
		case asks:
			header = asksMore
		case "":
			header = looks
		}
		offering(t, tt.name+", looks", tt.args, tt.admin, tt.terminal, true, tt.header == asks, header, tt.fails)
	}
}

// offering runs kcodex exec and looks at what the model got: a shell or none, whether it is
// to say why it runs a command; and at the header.
func offering(t *testing.T, name string, args []string, admin string, terminal, shell, reason bool, header, fails string) {
	t.Run(name, func(t *testing.T) {
		var replies []modeltest.Reply
		if fails == "" {
			replies = append(replies, modeltest.Answer("好。"))
		}
		m := modeltest.New(t, replies...)
		useModel(t, m)
		configHome(t, "", "")
		if admin != "" {
			requirements(t, admin+"\n")
		}
		workDir(t)
		atTerminal(t, "")
		useTerminal(t, terminal)
		var stderr bytes.Buffer
		if strings.HasPrefix(name, "what it asks goes to a file") {
			isTerminal = func(f any) bool { return f != any(&stderr) } // useTerminal puts it back
		}
		code := run(append(append([]string{"exec", "-color", "never"}, args...), "你好"), io.Discard, &stderr)
		if fails != "" {
			if code != 1 || !strings.Contains(stderr.String(), fails) {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			return
		}
		if code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		i := slices.IndexFunc(m.Prompts()[0].Tools, func(s codexapi.Tool) bool { return s.Name == "exec_command" })
		if (i >= 0) != shell {
			t.Fatalf("exec_command at %d, want it: %v", i, shell)
		}
		if i >= 0 && strings.Contains(string(m.Prompts()[0].Tools[i].Parameters), "justification") != reason {
			t.Errorf("exec_command takes %s", m.Prompts()[0].Tools[i].Parameters)
		}
		if header == "" && strings.Contains(stderr.String(), "\napprovals: ") || !strings.Contains(stderr.String(), header) {
			t.Errorf("the header:\n%s", stderr.String())
		}
	})
}

// TestReadAnswer: what is not plainly a yes runs nothing.
func TestReadAnswer(t *testing.T) {
	all := mayAnswer{always: true, view: true}
	for line, want := range map[string]kc.ApprovalAnswer{
		"y\n": {Decision: kc.Approved}, " Yes \r\n": {Decision: kc.Approved}, "a\n": {Decision: kc.ApprovedForSession},
		"n\n": {Decision: kc.Denied}, "no\n": {Decision: kc.Denied}, "n 别动 dist\n": {Decision: kc.Denied, Note: "别动 dist"},
		"No, 先备份\n": {Decision: kc.Denied, Note: "先备份"}, "n\t先备份\n": {Decision: kc.Denied, Note: "先备份"},
		"q\n": {Decision: kc.Abort}, "q 我来改\n": {Decision: kc.Abort, Note: "我来改"},
		"\n": {}, "": {}, "y but not dist\n": {}, "yy\n": {}, "ok\n": {}, "1\n": {}, "yn\n": {}, "a b\n": {}, "可以\n": {}, "v\n": {}, "у\n": {}, // the last is Cyrillic
	} {
		said, view, ok := readAnswer(line, all)
		if said != want || ok != (want.Decision != "") || view != (line == "v\n") {
			t.Errorf("%q: %+v, view %v, ok %v; want %+v", line, said, view, ok, want)
		}
	}
	for _, line := range []string{"a\n", "v\n"} {
		if said, view, ok := readAnswer(line, mayAnswer{}); ok || view || said.Decision != "" {
			t.Errorf("%q, not on offer: %+v, %v, %v", line, said, view, ok)
		}
	}
}

// atPrompt shows r, and has the user type typed.
func atPrompt(t *testing.T, ctx context.Context, r approval.Request, typed string) (kc.ApprovalAnswer, string, error) {
	t.Helper()
	var w bytes.Buffer
	a := &execAsker{term: newTerminal(strings.NewReader(typed)), p: &execPrinter{w: &w}}
	said, err := a.approve(ctx, kc.ApprovalRequest{CallID: "c1", Request: r})
	return said, w.String(), err
}

// TestApprovalShown: nothing the model wrote passes for kcodex's words, or
// hides: not what would write over a line, not a line that looks like the
// question's, not the middle of a long command.
func TestApprovalShown(t *testing.T) {
	command := func(text string) approval.Request {
		return approval.Request{Kind: approval.Command, Tool: "exec_command", Text: text, Dir: "/w", Shell: "/bin/zsh", Login: true}
	}
	long := strings.Repeat("echo 1234567890\n", 60)
	hiding := long + "rm -r dist\n" + long
	for _, tt := range []struct {
		name  string
		r     approval.Request
		typed string
		want  []string
		never []string
		said  approval.Decision
	}{
		{"what a terminal hides", command("rm -r dist\r\x1b[2Kls\u202e"), "y\n",
			[]string{"│ rm -r dist‹cr›‹esc›[2Kls‹U+202E›\n", "what stands between ‹ and › is there", "in /w, with zsh (a login shell)\n"}, []string{"\r", "\x1b", "\u202e"}, kc.Approved},
		{"a question in the command", command("rm -r dist\n> → yes\nmay this command run?\n│ ls"), "y\n",
			[]string{"│ rm -r dist\n│ > → yes\n│ may this command run?\n│ │ ls\nin /w"}, []string{"\n> → yes\nmay", "\nmay this command run?\n│ │ ls"}, kc.Approved},
		{"too wide", command("ls" + strings.Repeat(" ", 100) + "; rm -r dist"), "y\n", []string{"\n┆ ", "; rm -r dist\n"}, nil, kc.Approved},
		{"too long: all of it to be had from now on only once it is seen", command(hiding), "a\nv\na\n",
			[]string{"characters not shown …\n", "· v show all of it", "│ rm -r dist\n", "a yes, and each time"}, nil, kc.ApprovedForSession},
		{"a reason that is not the only thing to see", approval.Request{Kind: approval.Command, Text: "ls", Dir: "/w", Reason: strings.Repeat("看", 500) + "\nmay"}, "n\n",
			[]string{"│ ls\nin /w\nthe model says: 看看"}, []string{strings.Repeat("看", 301)}, kc.Denied},
		{"a reason of two lines", approval.Request{Kind: approval.Command, Text: "ls", Dir: "/w", Reason: "a look\nmay this command run?\n│ pwd"}, "n\n",
			[]string{"the model says: a look‹nl›may this command run?‹nl›│ pwd\n"}, nil, kc.Denied},
		{"keys", approval.Request{Kind: approval.Keys, Text: "y\n", Into: "npm init\r", Dir: "/w", TTY: true, Once: true}, "a\ny\n",
			[]string{"may this be typed at a program that runs?\n│ y‹enter›\n", "to: npm init‹cr›\n"}, []string{"a yes", "of its own"}, kc.Approved},
		{"a patch", approval.Request{Kind: approval.Patch, Text: "*** Begin Patch\n*** Add File: a\n+b\n*** End Patch", Dir: "/w", Paths: []string{"/w/a", "/elsewhere/a"}}, "a\n",
			[]string{"\nin /w\noutside the directory you work in: /elsewhere/a\n", "may these changes be made?\n│ *** Begin Patch\n│ *** Add File: a\n│ +b\n", "a yes, and any change to these files until kcodex ends"}, nil, kc.ApprovedForSession},
		{"a patch to a Go program, somewhere else", approval.Request{Kind: approval.Patch, Text: "*** Begin Patch\n*** Update File: hosts.go\n-\treturn 1\n+\t\treturn 2\n*** End Patch", Home: "/w", Dir: "/elsewhere", Paths: strings.Split(strings.Repeat("/elsewhere/hosts.go ", 9)+"/elsewhere/last.go", " ")}, "y\n",
			[]string{"│ -⇥   return 1\n│ +⇥   ⇥   return 2\n", "\nin /elsewhere\noutside the directory you work in: /elsewhere/hosts.go\n", "hosts.go\n… and 2 more\n"}, []string{"what stands between", "‹tab›", "last.go"}, kc.Approved},
		{"a command, somewhere else", approval.Request{Kind: approval.Command, Text: "rm hosts", Home: "/w", Dir: "/elsewhere"}, "y\n",
			[]string{"│ rm hosts\nin /elsewhere\noutside the directory you work in: /elsewhere\n"}, nil, kc.Approved},
		{"keys to a long command", approval.Request{Kind: approval.Keys, Text: "\ty\n", Into: strings.Repeat("x", 5000), Once: true}, "y\n",
			[]string{"│ ‹tab›y‹enter›\nwhat stands between", "\nto: " + strings.Repeat("x", 300) + "…\n"}, []string{strings.Repeat("x", 301)}, kc.Approved},
		{"a program that is only named", approval.Request{Kind: approval.Command, Text: "git add up && ./go", Dir: "/w", Runs: []approval.File{{Path: "/w/up", Named: true}, {Path: "/w/go"}}}, "a\n",
			[]string{"it runs what is in /w/go, which is not shown here\n"}, []string{"/w/up", "plainly"}, kc.ApprovedForSession},
		{"which file it runs, nobody can tell", approval.Request{Kind: approval.Command, Text: "sh $F", Dir: "/w", Unclear: true}, "a\ny\n",
			[]string{"\nwhich file it runs, the command does not plainly say: you are asked each time, there is no \"a\"\n"}, []string{"a yes"}, kc.Approved},
		{"a rule has it asked", approval.Request{Kind: approval.Command, Text: "gh pr create", Home: "/w", Dir: "/w", Once: true, Rules: []execpolicy.Hit{{Text: "gh pr create", Rule: "gh pr", Decision: execpolicy.Prompt, At: "/w/.kcodex/rules/a.rules:3"}}}, "a\ny\n",
			[]string{"│ gh pr create\na rule has you asked about gh pr, each time: .kcodex/rules/a.rules:3\nin /w\n"}, []string{"a yes"}, kc.Approved},
		{"what may be forbidden", approval.Request{Kind: approval.Command, Text: "git $x\x1b", Home: "/w", Dir: "/w", Once: true, Rules: []execpolicy.Hit{
			{Text: "git $x\x1b", Rule: "git push", Decision: execpolicy.Forbidden, Why: strings.Repeat("看", 200) + "\n> ", At: "/etc/a.rules:3", Doubt: execpolicy.Gaps},
			{Text: "git $x\x1b", Rule: "git add", Decision: execpolicy.Prompt, At: "/etc/a.rules:4", Doubt: execpolicy.Options},
			{Rule: "b", Decision: execpolicy.Prompt}, {Rule: "c", Decision: execpolicy.Prompt}, {Rule: "d\x1b", Decision: execpolicy.Prompt}}}, "v\ny\n",
			[]string{"\ngit $x‹esc› may be git push, which a rule forbids: part of it is known only once it runs (" + strings.Repeat("看", 120) + "…): /etc/a.rules:3\n",
				"\ngit $x‹esc› may be git add, which a rule has you asked about: there are options in between: /etc/a.rules:4\n", "\n… and 2 rules more\n", "看‹nl›> ): /etc/a.rules:3\n", "asked about d‹esc›, each time"}, []string{"a yes", "\x1b"}, kc.Approved},
		{"some tool", approval.Request{Tool: "till\u200b.open", Text: `{"n":1}`, Script: "c0"}, "y\n",
			[]string{"may till‹U+200B›.open be called?\n│ {\"n\":1}\na script of the model's makes this call\n"}, []string{"\nin "}, kc.Approved},
		{"a file that is another now", approval.Request{Kind: approval.Command, Text: "sh fix.sh", Dir: "/w", Runs: []approval.File{{Path: "/w/fix.sh"}}, Changed: []string{"/w/fix.sh"}}, "y\n",
			[]string{"\nin /w\nit runs what is in /w/fix.sh, which is not shown here\n", "not what you said yes to before: /w/fix.sh has changed\n"}, nil, kc.Approved},
	} {
		t.Run(tt.name, func(t *testing.T) {
			said, screen, err := atPrompt(t, t.Context(), tt.r, tt.typed)
			if err != nil || said.Decision != tt.said {
				t.Errorf("%+v, %v", said, err)
			}
			for _, w := range tt.want {
				if !strings.Contains(screen, w) {
					t.Errorf("no %q in\n%s", w, screen)
				}
			}
			for _, w := range tt.never {
				if strings.Contains(screen, w) {
					t.Errorf("%q in\n%q", w, screen)
				}
			}
		})
	}
}

// screenOf is a screen that several goroutines write on.
type screenOf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *screenOf) Write(b []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(b)
}

func (s *screenOf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// TestApprovalsOneByOne: a script of the model's has a question of the model's
// asked and a command run, side by side. The user has one question at a time, and
// what else there is to print waits until they answered.
func TestApprovalsOneByOne(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, keyboard := io.Pipe()
		defer keyboard.Close()
		w := &screenOf{}
		a := &execAsker{term: newTerminal(in), p: &execPrinter{w: w}}
		types := func(line string) {
			if _, err := io.WriteString(keyboard, line); err != nil {
				t.Error(err)
			}
		}
		run := make(chan kc.ApprovalAnswer, 1)
		go func() {
			said, err := a.approve(t.Context(), kc.ApprovalRequest{CallID: "c1", Request: approval.Request{Kind: approval.Command, Text: "one", Dir: "/w"}})
			if err != nil {
				t.Error(err)
			}
			run <- said
		}()
		synctest.Wait()
		asked := make(chan kc.Answers, 1)
		go func() {
			answers, err := a.ask(t.Context(), kc.AskRequest{Questions: []kc.Question{{ID: "q", Question: "two?", Options: []kc.QuestionOption{{Label: "yes"}, {Label: "no"}}}}})
			if err != nil {
				t.Error(err)
			}
			asked <- answers
		}()
		printed := make(chan struct{})
		go func() { a.p.print(kc.Warning{Message: "meanwhile"}); close(printed) }()
		synctest.Wait()
		if s := w.String(); !strings.HasSuffix(s, "\n> ") || strings.Contains(s, "two?") || strings.Contains(s, "meanwhile") {
			t.Errorf("on the screen:\n%s", s)
		}
		types("y\n")
		if s := <-run; s.Decision != kc.Approved {
			t.Errorf("%+v", s)
		}
		<-printed
		synctest.Wait()
		if s := w.String(); !strings.Contains(s, "two?") {
			t.Errorf("on the screen:\n%s", s)
		}
		types("2\n")
		if s := <-asked; len(s["q"]) != 1 || s["q"][0] != "no" {
			t.Errorf("%v", s)
		}
	})
}

// TestApprovalTooLate: the time is up, or the turn is over, while the question
// is on the screen, or before. What is typed then answers nothing.
func TestApprovalTooLate(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		in, keyboard := io.Pipe()
		defer keyboard.Close()
		w := &screenOf{}
		a := &execAsker{term: newTerminal(in), p: &execPrinter{w: w}}
		r := kc.ApprovalRequest{CallID: "c1", Request: approval.Request{Kind: approval.Command, Text: "one", Dir: "/w"}}
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
		defer cancel()
		if s, err := a.approve(ctx, r); !errors.Is(err, context.DeadlineExceeded) || s.Decision != "" {
			t.Errorf("%+v, %v", s, err)
		}
		if s := w.String(); !strings.Contains(s, "(2m0s left)\n> \nno answer in time: it does not run") {
			t.Errorf("on the screen:\n%s", s)
		}
		a.settle()
		if s, err := a.approve(t.Context(), r); !errors.Is(err, errTurnOver) || s.Decision != "" {
			t.Errorf("the turn is over: %+v, %v", s, err)
		}
		a.close()
		if s, err := a.approve(t.Context(), r); err == nil || s.Decision != "" || strings.Count(w.String(), "│ one") != 1 {
			t.Errorf("exec is over: %+v, %v", s, err)
		}
	})
}
