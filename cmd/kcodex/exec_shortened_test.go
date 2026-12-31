package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/shorten"
	"github.com/programming-pupil/kernel-codex/tokencount"
)

// TestExecShortened: a session is resumed on another model. What was read is made
// short, in one line on stderr; the files are where it says; and with the feature off
// nothing is. Lesson 101.
func TestExecShortened(t *testing.T) {
	home := configHome(t, "", "")
	read := modeltest.Call("", "read_file", `{"path":"log.txt"}`)
	var replies []modeltest.Reply
	for _, id := range []string{"c1", "c2", "c3", "c4", "c5"} {
		read.CallID = id
		replies = append(replies, modeltest.Calls(read))
	}
	m := modeltest.New(t, append(replies, modeltest.Answer("好。"), modeltest.Answer("一。"), modeltest.Answer("二。"))...)
	useModel(t, m)
	workDir(t)
	if err := os.WriteFile("log.txt", []byte(strings.Repeat("2031-05-06T07:00:00 ok\n", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	id, _ := execRun(t, "读五遍")
	if _, stderr := exec0(t, "exec", "resume", "-c", "features.shortened_outputs=false", "-m", "gpt-6-luna", id, "好了吗"); strings.Contains(stderr, "made short") {
		t.Errorf("off, it says\n%s", stderr)
	}
	_, stderr := exec0(t, "exec", "resume", "-m", "gpt-6.2-sol", id, "好了吗")
	line := regexp.MustCompile(`(?m)^older tool results: 4 made short for the model, about ([0-9,]+) tokens → about ([0-9,]+)\. The server has nothing of the conversation in its cache now, so it costs nothing\. All of it is in (\S+)$`).FindStringSubmatch(stderr)
	if line == nil {
		t.Fatalf("stderr is\n%s", stderr)
	}
	files, err := os.ReadDir(line[3])
	if real, e := filepath.EvalSymlinks(home); err != nil || e != nil || len(files) != 4 || !strings.HasPrefix(line[3], real) {
		t.Errorf("%d files in %s, %v", len(files), line[3], err)
	}
	short := 0
	for _, it := range m.Prompts()[7].Input {
		if it.IsToolOutput() && shorten.Done(it.Output) {
			short++
		}
	}
	if short != 4 {
		t.Errorf("%d are short in the request", short)
	}
}

func TestShortenedLine(t *testing.T) {
	size := func(n int64) tokencount.Size { return tokencount.Size{Counted: n} }
	for _, tt := range []struct {
		ev   engine.Shortened
		want string
	}{
		{engine.Shortened{Why: shorten.Paid, Outputs: 1, Dir: "/d", Before: size(20_000), After: size(9_000)},
			"older tool results: 1 made short for the model, about 20,000 tokens → about 9,000. Sent along so far, they have cost what it costs to be rid of them. All of it is in /d"},
		{engine.Shortened{Why: shorten.Full, Outputs: 9, Pictures: 1, Dir: "/d", Before: size(20_000), After: size(9_000)},
			"older tool results: 9 made short for the model (1 picture), about 20,000 tokens → about 9,000. That is room enough to go on without a summary. All of it is in /d"},
		{engine.Shortened{Why: shorten.Heavy, Outputs: 2, Pictures: 2, Before: size(20_000), After: size(9_000)},
			"older tool results: 2 made short for the model (2 pictures), about 20,000 tokens → about 9,000. The pictures were getting too large for a request"},
	} {
		if got := shortened(tt.ev); got != tt.want {
			t.Errorf("got\n%s\nwant\n%s", got, tt.want)
		}
	}
}
