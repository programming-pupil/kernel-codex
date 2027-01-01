package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	kc "github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/remember"
)

// Lesson 116: p, and what there is to read before it and after.

// TestApprovalKeeps: what is kept is said before, rule by rule, to the letter; and p is an answer
// only where it was.
func TestApprovalKeeps(t *testing.T) {
	r := approval.Request{Kind: approval.Command, Text: "make test && touch b", Dir: "/w", Keep: []remember.Offer{
		{Words: []string{"make", "test"}, Project: true, As: "make test clean", Not: "make deploy"}, {Words: []string{"./a b.sh"}, Project: true}, {Words: []string{"touch"}, Not: "rm a.txt"}}}
	said, screen, err := atPrompt(t, t.Context(), r, "P\n")
	if err != nil || said.Decision != kc.ApprovedFromNowOn {
		t.Errorf("%+v, %v", said, err)
	}
	const want = `
p is for this project, from now on, and lets run whatever begins with
  make test    so make test clean too, but not make deploy
  './a b.sh'
  touch    but not rm a.txt
  what that does is up to the files of the project: if they change, you are not asked again
y yes, this once
a yes, and each time it is this command, here, until kcodex ends
p yes, and whatever begins so, in this project, from now on
n no (n and a few words: the model reads them) · q no, and stop
> → yes, from now on
`
	if !strings.HasSuffix(screen, want) {
		t.Errorf("the screen is\n%s", screen)
	}
	long := r
	long.Text = strings.Repeat("make test\n", 60)
	for name, tt := range map[string]struct {
		r           approval.Request
		typed, want string
		said        approval.Decision
	}{
		"why not": {approval.Request{Kind: approval.Command, Text: "rm a", NoKeep: "rm\x1b is not on the list"}, "p\ny\n", "\nthere is no \"p\", yes from now on: rm‹esc› is not on the list\ny yes · a yes", kc.Approved},
		"what kcodex goes by": {approval.Request{Kind: approval.Patch, Text: "*** Begin Patch\n*** Add File: .kcodex/rules/a.rules\n+prefix_rule([\"make\"])\n*** End Patch", Dir: "/w", Paths: []string{"/w/.kcodex/rules/a.rules"}, Own: []string{"/w/.kcodex/rules/a.rules"}, Once: true}, "a\np\ny\n",
			"\nin /w\n/w/.kcodex/rules/a.rules says what kcodex may do, such as which commands run without a question: you are asked about it each time\ny yes · n no", kc.Approved},
		"nothing":                  {approval.Request{Kind: approval.Command, Text: "rm a"}, "p\ny\n", "│ rm a\ny yes · a yes", kc.Approved},
		"now all has been seen":    {long, "p\nv\np\n", "characters not shown …\n", kc.ApprovedFromNowOn},
		"it has not all been seen": {long, "p\ny\n", "characters not shown …\n", kc.Approved},
		"p and a word":             {r, "p but not touch\ny\n", "> y yes, this once\n", kc.Approved},
	} {
		t.Run(name, func(t *testing.T) {
			said, screen, err := atPrompt(t, t.Context(), tt.r, tt.typed)
			if err != nil || said.Decision != tt.said || !strings.Contains(screen, tt.want) || tt.r.Keep == nil && strings.Contains(screen, "\np yes") {
				t.Errorf("%+v, %v\n%s", said, err, screen)
			}
		})
	}
}

// TestDebugAskedOwn: the rules at home are kcodex's own too, and no yes is for good there.
func TestDebugAskedOwn(t *testing.T) {
	bashed(t, nil)
	workDir(t)
	home, err := filepath.EvalSymlinks(configHome(t, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "rules", "a.rules")
	if code, out, errs := runKcodex(t, "debug", "asked", "touch "+file); code != 3 || !strings.Contains(out, "\n"+file+" says what kcodex may do, ") || strings.Contains(out, "p is for") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
}

// again is another kcodex in the folder the test is in: with nobody there, it runs line.
func again(t *testing.T, line string, args ...string) (screen string) {
	t.Helper()
	useModel(t, modeltest.New(t, modeltest.Calls(shellCall("c1", line, "")), modeltest.Answer("好了。")))
	var stderr bytes.Buffer
	if code := run(append([]string{"exec", "-color", "never"}, append(args, "做吧")...), io.Discard, &stderr); code != 0 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	return stderr.String()
}

// TestExecKeeps: said once, in one kcodex; the next does not ask, and says where it has it from.
// list and remove know it by its words, and then it is asked about again.
func TestExecKeeps(t *testing.T) {
	bashed(t, nil)
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt | tail -n 1", "")), modeltest.Calls(shellCall("c2", "touch b.txt", "")), modeltest.Answer("好了。"))
	code, screen, files := looking(t, m, "p\n")
	if code != 0 || strings.Join(files, " ") != "a.txt b.txt" || strings.Count(screen, "may this command run?") != 1 {
		t.Fatalf("exit %d, there are %q:\n%s", code, files, screen)
	}
	at := regexp.MustCompile(`\n> → yes, from now on\nkept in (/.*/rules/saved/\S+\.rules)\n  to take it back: kcodex execpolicy remove touch\n`).FindStringSubmatch(screen)
	if at == nil {
		t.Fatalf("it does not say where that is kept:\n%s", screen)
	}
	path := at[1]
	home := os.Getenv("KCODEX_HOME")
	if real, _ := filepath.EvalSymlinks(home); filepath.Dir(path) != filepath.Join(real, "rules", "saved") {
		t.Errorf("it is kept in %s", path)
	}

	said := regexp.MustCompile(`yes, and from now on, said the user after \S+, kept in ` + regexp.QuoteMeta(path) + `\n +touch a\.txt \| tail -n 1\n`)
	_, sessions, _ := runKcodex(t, "sessions", "list")
	id, _, _ := strings.Cut(sessions, " ")
	if code, out, errs := runKcodex(t, "sessions", "approvals", id); code != 0 || !said.MatchString(out) {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	screen = again(t, "touch c.txt")
	if _, err := os.Stat("c.txt"); err != nil || !strings.Contains(screen, "\ncommand rules: 1 in "+path+" (you said yes from now on)\n") {
		t.Errorf("%v\n%s", err, screen)
	}
	// Where nobody is asked and nothing else runs, it is enough for the model to have a shell.
	screen = again(t, "touch e.txt", "-c", "approval_policy=never", "-disable", "read_only_commands")
	if _, err := os.Stat("e.txt"); err != nil || !strings.Contains(screen, "a command runs if a rule allows it, and no other\n") {
		t.Errorf("%v\n%s", err, screen)
	}
	if code, out, errs := runKcodex(t, "debug", "asked", "touch d.txt"); code != 0 || !strings.Contains(out, "runs without asking\na rule allows touch: "+path+":7\n") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}

	// Whatever else there is, list has it, and who wrote it.
	systemConfigFile = filepath.Join(home, "etc", "config.toml") // configHome puts it back; it has its rules next to it too
	ruleFile(t, home, "default.rules", "prefix_rule([\"git\", [\"log\", \"diff\"]])\nprefix_rule([\"touch\", \"no\"], \"forbidden\")\n")
	code, out, errs := runKcodex(t, "execpolicy", "list")
	want := regexp.MustCompile(`^in this project you said yes from now on to what begins with\n  touch  \d{4}-\d\d-\d\d, in session [0-9a-f-]+, asked about c1\nin /.*\.rules\n\nthese somebody wrote, and only an editor takes them out\n  allow      git log\|diff  /.*/default\.rules:1\n  forbidden  touch no      /.*/default\.rules:2\n$`)
	if code != 0 || errs != "" || !want.MatchString(out) {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}

	for _, tt := range []struct {
		args []string
		code int
		out  string
		errs string
	}{
		{[]string{"rm"}, 1, "", "kcodex: in this project you did not say yes from now on to what begins with rm\n"},
		{[]string{"touch", "a.txt"}, 1, "", "kcodex: in this project you did not say yes from now on to what begins with touch a.txt\n  there is touch, in " + path + ":7\n"},
		{[]string{"git log"}, 1, "", "kcodex: in this project you did not say yes from now on to what begins with git log\n"},
		{nil, 2, "", "Usage: kcodex execpolicy list\n"},
		{[]string{"-x"}, 2, "", "Usage: kcodex execpolicy list\n"},
		{[]string{"touch"}, 0, "gone: touch, from " + path + ". You are asked again; a session that is open goes by it until it ends.\n", ""},
		{[]string{"touch"}, 1, "", "kcodex: in this project you did not say yes from now on to what begins with touch\n"},
	} {
		code, out, errs := runKcodex(t, append([]string{"execpolicy", "remove"}, tt.args...)...)
		if code != tt.code || out != tt.out || !strings.HasPrefix(errs, tt.errs) || (tt.errs == "") != (errs == "") {
			t.Errorf("remove %q: exit %d\n%s%s\nwant %d\n%s%s", tt.args, code, out, errs, tt.code, tt.out, tt.errs)
		}
	}
	if screen := again(t, "touch d.txt"); !strings.Contains(screen, "did not run") {
		t.Errorf("it is gone, and:\n%s", screen)
	}
	if code, out, _ := runKcodex(t, "execpolicy", "list"); code != 0 || !strings.HasPrefix(out, "you said yes from now on to nothing in this project\n\nthese somebody") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, out, _ := runKcodex(t, "sessions", "list"); out == "" {
		t.Error("no session")
	}
}

// TestExecKeepsElsewhere: another project was not meant, and in one the user does not trust they
// cannot say so.
func TestExecKeepsElsewhere(t *testing.T) {
	bashed(t, nil)
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", "")), modeltest.Answer("好了。"))
	if _, screen, _ := looking(t, m, "p\n"); !strings.Contains(screen, "\nkept in ") {
		t.Fatal(screen)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	workDir(t)
	if screen := again(t, "touch b.txt"); !strings.Contains(screen, "did not run") || strings.Contains(screen, "command rules") {
		t.Errorf("in another project:\n%s", screen)
	}
	t.Chdir(here)
	real, err := filepath.EvalSymlinks(here)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(os.Getenv("KCODEX_HOME"), "config.toml"), []byte("[projects.\""+real+"\"]\ntrust_level = \"untrusted\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if screen := again(t, "touch b.txt"); !strings.Contains(screen, "did not run") {
		t.Errorf("untrusted by now:\n%s", screen)
	}
	if code, out, _ := runKcodex(t, "debug", "asked", "touch b.txt"); code != 3 || strings.Contains(out, "\"p\"") || strings.Contains(out, "p is for") {
		t.Errorf("exit %d\n%s", code, out)
	}
	for _, args := range [][]string{{"list"}, {"remove", "touch"}} {
		if code, _, errs := runKcodex(t, append([]string{"execpolicy"}, args...)...); code != 1 || !strings.HasPrefix(errs, "kcodex: the config says that this project is untrusted: ") {
			t.Errorf("%q: exit %d\n%s", args, code, errs)
		}
	}
}

// TestKeptSeen: what shows a request before it is sent, and the tools, goes by what was kept as
// exec does.
func TestKeptSeen(t *testing.T) {
	bashed(t, nil)
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", "")), modeltest.Answer("好了。"))
	if _, screen, _ := looking(t, m, "p\n"); !strings.Contains(screen, "\nkept in ") {
		t.Fatal(screen)
	}
	if code, out, errs := runKcodex(t, "debug", "prompt-input", "-blocks", "做吧"); code != 0 || !strings.Contains(out, "said yes, from now on, to every command") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	for _, there := range []bool{true, false} { // and once it is taken back
		if code, out, errs := runKcodex(t, "debug", "tools", "-c", "approval_policy=never", "-disable", "read_only_commands"); code != 0 || strings.Contains(out, "exec_command") != there {
			t.Errorf("it is there %v: exit %d\n%s%s", there, code, out, errs)
		}
		runKcodex(t, "execpolicy", "remove", "touch")
	}
}

// TestExecPolicyRemoveAllTheSame: taken back, and it runs all the same: the user hears why.
func TestExecPolicyRemoveAllTheSame(t *testing.T) {
	workDir(t)
	home := configHome(t, "", "")
	stack, err := loadStack(configFlags{})
	if err != nil {
		t.Fatal(err)
	}
	c, err := stack.CommandRules()
	if err != nil {
		t.Fatal(err)
	}
	for _, words := range []string{"make test lint", "make test", "go test"} {
		if _, err := c.Saved.Keep([][]string{strings.Fields(words)}, remember.From{}); err != nil {
			t.Fatal(err)
		}
	}
	if code, out, errs := runKcodex(t, "execpolicy", "remove", "--", "make", "test", "lint"); code != 0 || strings.Count(out, "\n") != 1 {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	text := readFile(t, c.Saved.Path())
	if err := os.WriteFile(c.Saved.Path(), []byte(text+"prefix_rule([\"npm\"])\nprefix_rule([\"git\", [\"add\", \"commit\"]])\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, out, errs := runKcodex(t, "execpolicy", "list"); !strings.Contains(out, "\n  npm             by hand, and does not let all of that run: put it in default.rules, in the folder above\n  git add|commit  by hand\n") {
		t.Errorf("list says\n%s%s", out, errs)
	}
	ruleFile(t, home, "default.rules", `prefix_rule(["go"])`)
	if code, out, errs := runKcodex(t, "execpolicy", "remove", "go test"); code != 0 || !strings.Contains(out, "\nBut it runs without a question all the same, for there is go, in /") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
}

// TestKeyedNotKept: what has a key in it is not to be had from now on, and the user reads why; nor is it in force if it was kept
// before that was so, or somebody wrote it there; and the list does not show the key. Lesson 117.
func TestKeyedNotKept(t *testing.T) {
	bashed(t, nil)
	workDir(t)
	configHome(t, "", "")
	const line = "sh tools/send.sh --token=made-up-0123456789"
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("tools/send.sh", "true\n")
	said, _, ok := savedRules(io.Discard)
	if !ok {
		t.Fatal("there is no place to keep a yes")
	}
	write(said.Saved.Path(), remember.Text(strings.Fields(line))+"\n"+remember.Text([]string{"make", "test"})+"\n")
	if code, out, errs := runKcodex(t, "debug", "asked", line); code != 3 || !strings.Contains(out, "│ "+line+"\n") || !strings.HasSuffix(out, "\nthere is no \"p\", yes from now on: there may be a key in it\n") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	if code, out, errs := runKcodex(t, "debug", "asked", "make test"); code != 0 {
		t.Errorf("make test: exit %d\n%s%s", code, out, errs)
	}
	if _, out, _ := runKcodex(t, "execpolicy", "list"); !strings.Contains(out, "\n  sh tools/send.sh --token=…  by hand, and does not let all of that run") || strings.Contains(out, "made-up") {
		t.Error(out)
	}
	if code, out, errs := runKcodex(t, "execpolicy", "remove", "sh tools/send.sh"); code != 1 || strings.Contains(out+errs, "made-up") || !strings.Contains(errs, "there is sh tools/send.sh --token=…, in") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
	if code, out, errs := runKcodex(t, "execpolicy", "remove", line); code != 0 || strings.Contains(out+errs, "made-up") || strings.Contains(readFile(t, said.Saved.Path()), "made-up") {
		t.Errorf("exit %d\n%s%s", code, out, errs)
	}
}
