package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tokencount"
	"github.com/programming-pupil/kernel-codex/trial"
)

// Lesson 79

const compareTOML = `
runs = 4
[a]
name = "now"
[b]
name = "short"
find = "你是 kcodex，"
[[task]]
name = "hi"
say = "在吗"
good = { says = "^在" }
[[task]]
name = "bye"
guard = true
runs = 1
say = "再见"
good = { calls = "f" }
bad = { says = "f" }
`

// TestDebugCompare: without -send it says what it takes, and sends nothing;
// with it, what came of it. The requests are exec's, one the same as
// another but for the words and the task.
func TestDebugCompare(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	if err := os.WriteFile("hi.toml", []byte(compareTOML), 0o666); err != nil {
		t.Fatal(err)
	}
	compared := func(m *modeltest.Model, want int, args ...string) (string, string) {
		t.Helper()
		useModel(t, m)
		var stdout, stderr bytes.Buffer
		if code := run(append([]string{"debug", "compare"}, args...), &stdout, &stderr); code != want {
			t.Fatalf("%q: exit code = %d, stderr: %s", args, code, stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	plan, _ := compared(modeltest.New(t), 0, "hi.toml")
	for _, want := range []string{
		"a  now: as it is\nb  short: 0 bytes put in the place of 16\n",
		"  hi\n", "  bye (guard)\n",
		"10 requests to gpt-6-luna, about ", " tokens of input. None is sent: -send 10 sends them.\n",
		"4 runs of each show, 4 times in 5, a gain from 0% good to 100%. A smaller one is mostly missed.\n",
	} {
		if !strings.Contains(plan, want) {
			t.Errorf("no %q in\n%s", want, plan)
		}
	}
	if _, err := os.Stat("hi.replies"); err == nil {
		t.Error("a plan leaves something behind")
	}
	if _, stderr := compared(modeltest.New(t), 1, "-send", "9", "hi.toml"); !strings.Contains(stderr, "10 requests are still to go out, and only 9 may: none did") {
		t.Errorf("9 of 10: %s", stderr)
	}

	// The order: hi a b, bye b a, then hi b a, a b, b a.
	in, out := modeltest.Answer("在。"), modeltest.Answer("不在。")
	call := modeltest.Items(modeltest.Call("c1", "f", `{}`))
	m := modeltest.New(t, out, in, call, modeltest.Answer("再见。"), in, out, out, in, in, out)
	got, _ := compared(m, 0, "-send", "10", "-v", "hi.toml")
	for _, want := range []string{
		"hi-a-01          bad      不在。\n", "bye-a-01         unclear  再见。\n", "bye-b-01         good     [f {}]\n",
		"4        0        4  hi\n", "1        0        1  bye (guard), unclear: 1 of a, 0 of b\n",
		"b is better. Were the two the same, luck would give b such a lead 1 time in 70.\nThe guards: no sign that b does worse. 1 run of each shows a drop from always to half the time 0 times in 100.\n10 replies: ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("no %q in\n%s", want, got)
		}
	}
	for i, p := range m.Prompts() {
		if p.CacheKey != "" || p.Meta != nil || len(p.Tools) == 0 || p.Input[len(p.Input)-1].Role != "user" {
			t.Errorf("request %d: key %q, meta %v, %d tools, ends with %+v", i, p.CacheKey, p.Meta, len(p.Tools), p.Input[len(p.Input)-1])
		}
	}

	// Judged by another rule, for nothing.
	if err := os.WriteFile("hi.toml", []byte(strings.Replace(compareTOML, `"^在"`, `"在"`, 1)), 0o666); err != nil {
		t.Fatal(err)
	}
	got, _ = compared(modeltest.New(t), 0, "-c", "features.current_time_reminder=true", "hi.toml") // the time of day is left out of it
	if !strings.Contains(got, "a is good every time") || !strings.Contains(got, "The rules for good and bad are others") {
		t.Errorf("judged again:\n%s", got)
	}
}

// TestDebugCompareStopped: Ctrl+C in the middle: what came is kept, nothing
// is said of who is ahead, and how to go on is.
func TestDebugCompareStopped(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	if err := os.WriteFile("hi.toml", []byte(compareTOML), 0o666); err != nil {
		t.Fatal(err)
	}
	g := modeltest.NewGate()
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。").Hold(0, g))
	useModel(t, m)
	ctx, stop := context.WithCancel(t.Context())
	go func() { <-g.Reached(); stop() }()
	var stdout, stderr bytes.Buffer
	err := compare(ctx, configFlags{}, compareOptions{file: "hi.toml", keep: "r", send: 10}, &stdout, &stderr)
	if err == nil || err.Error() != "interrupted" || stdout.Len() > 0 {
		t.Errorf("%v, said %q", err, stdout.String())
	}
	if want := "1 of 10 replies are in. Nothing is said of them before all are; the same command sends the other 9\n"; !strings.HasSuffix(stderr.String(), want) {
		t.Errorf("stderr %q", stderr.String())
	}
	if files, _ := filepath.Glob("r/hi-*"); len(files) != 1 {
		t.Errorf("kept %q", files)
	}
}

// TestDebugCompareAnywhere: a trial is the same at a terminal, where exec
// would let the model ask, and away from it.
func TestDebugCompareAnywhere(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	if err := os.WriteFile("hi.toml", []byte(compareTOML), 0o666); err != nil {
		t.Fatal(err)
	}
	useModel(t, modeltest.New(t))
	for _, where := range []string{"away", "at a terminal"} {
		if where == "at a terminal" {
			atTerminal(t, "")
		}
		var stdout, stderr bytes.Buffer
		if code := run([]string{"debug", "compare", "-yolo", "-requests", "hi.toml"}, &stdout, &stderr); code != 0 {
			t.Errorf("%s: exit code = %d, stderr: %s", where, code, stderr.String())
		}
	}
}

// TestDebugCompareMistakes: a mistake in the file, or in what it wants
// changed, and nothing goes out.
func TestDebugCompareMistakes(t *testing.T) {
	configHome(t, "", "")
	workDir(t)
	for _, tt := range []struct {
		toml, want string
	}{
		{strings.Replace(compareTOML, "你是 kcodex，", "你是 Codex，", 1), `hi.toml: b: find: kcodex does not say "你是 Codex，"`},
		{strings.Replace(compareTOML, "你是 kcodex，", "", 1), "hi.toml: a and b say the same"},
		{compareTOML + "[c]", "hi.toml: no such key: c"},
	} {
		if err := os.WriteFile("hi.toml", []byte(tt.toml), 0o666); err != nil {
			t.Fatal(err)
		}
		useModel(t, modeltest.New(t))
		var stdout, stderr bytes.Buffer
		if code := run([]string{"debug", "compare", "-send", "10", "hi.toml"}, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tt.want) {
			t.Errorf("exit code = %d, stderr: %s, want %q", code, stderr.String(), tt.want)
		}
	}
}

// TestVerdict: each thing there is to say of two counts.
func TestVerdict(t *testing.T) {
	for _, tt := range []struct {
		runs, a, b int
		want       string
	}{
		{10, 0, 5, "b is better. Were the two the same, luck would give b such a lead 1 time in 61."},
		{10, 8, 1, "b is worse. Were the two the same, luck would give a such a lead 1 time in 365."},
		{10, 6, 8, "No telling: were the two the same, b would do as well as this against a, or better, 31 times in 100.\n" +
			`That is not "the same": with so few runs, even a b that is always good would hardly have shown.`},
		{20, 6, 8, "No telling: were the two the same, b would do as well as this against a, or better, 37 times in 100.\n" +
			`That is not "the same": only a b that is good 80% of the time or more would have shown, 4 times in 5.`},
		{5, 5, 5, "No telling: were the two the same, b would do as well as this against a, or better, 100 times in 100.\n" +
			"a is good every time: there is nothing for b to gain. Try a harder task."},
		{5, 0, 0, "No telling: were the two the same, b would do as well as this against a, or better, 100 times in 100.\n" +
			"Neither is ever good: try an easier task, or say it another way."},
	} {
		if got := verdict([]trial.Tally{{Runs: tt.runs, A: tt.a, B: tt.b}}); got != tt.want {
			t.Errorf("%d: %d, %d:\n%s\nwant\n%s", tt.runs, tt.a, tt.b, got, tt.want)
		}
	}
	if got, want := guarded([]trial.Tally{{Runs: 10, A: 10, B: 4}}), "The guards: b does worse. Were the two the same, luck would give a such a lead 1 time in 184."; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestDebugCompareNeed(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run([]string{"debug", "compare", "-need", "0,50%"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	const want = `a good 0% of the time, b 50%: how often it shows
    3 runs of each   12 times in 100
    5 runs of each   19 times in 100
    8 runs of each   64 times in 100
   10 runs of each   83 times in 100
`
	if stdout.String() != want {
		t.Errorf("got:\n%s\nwant:\n%s", stdout.String(), want)
	}
	for _, bad := range []string{"60", "80,60", "a,b", "50,101"} {
		if code := run([]string{"debug", "compare", "-need", bad}, &stdout, &stderr); code != 2 {
			t.Errorf("-need %s: exit code = %d", bad, code)
		}
	}
}

// TestPlanCountsTools: what a request takes is said with its tools in it,
// where a model has them beside the input. Lesson 88.
func TestPlanCountsTools(t *testing.T) {
	p := model.Prompt{Model: "gpt-5.5", Input: []codexapi.Item{codexapi.UserMessage("在吗")},
		Tools: []codexapi.Tool{{Type: "function", Name: "refund", Description: strings.Repeat("Says what became of a refund. ", 50), Parameters: []byte(`{"type":"object"}`)}}}
	reqs := []trial.Request{{Version: "a", Run: 1, Prompt: p}}
	var out bytes.Buffer
	if err := printPlan(&out, &trial.Trial{Tasks: []trial.Task{{Name: "hi", Runs: 1}}}, reqs, reqs); err != nil {
		t.Fatal(err)
	}
	if n := tokencount.Items(p.Input) + tokencount.Tools(p.Tools); n < 300 || !strings.Contains(out.String(), "about "+thousands(int(n))+" tokens of input") {
		t.Errorf("want about %d tokens in\n%s", n, out.String())
	}
}
