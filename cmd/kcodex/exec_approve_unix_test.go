//go:build darwin || linux

package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 110, at a real terminal, with a real shell behind it.

// made are the files the commands made in p's directory.
func made(t *testing.T, p *typist) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join(p.dir, "*.txt"))
	if err != nil {
		t.Fatal(err)
	}
	for i := range files {
		files[i] = filepath.Base(files[i])
	}
	return files
}

// TestExecApproveTypedAhead: y was typed before there was a question, and once
// more than was asked for. Each question waits for a y of its own.
func TestExecApproveTypedAhead(t *testing.T) {
	g := modeltest.NewGate()
	api := apitest.New(t, modeltest.Calls(shellCall("c1", "touch a.txt", "")).Hold(0, g), modeltest.Calls(shellCall("c2", "touch b.txt"+strings.Repeat(" ", 80)+"; touch c.txt", "")), modeltest.Answer("好了。"))
	p := atRealTerminal(t, api, "$A 做吧")
	g.Wait(t)
	p.types("y\n")
	g.Open()
	p.sees("touch a.txt")
	p.sees("> ")
	if files := made(t, p); strings.Contains(p.seen, "→") || len(files) > 0 {
		t.Fatalf("answered with what was typed before: %v\n%s", files, p.seen)
	}
	p.types("y\ny\n")
	p.sees("touch b.txt")
	p.sees("; touch c.txt\n")
	if files := made(t, p); strings.Count(p.seen, "→") != 1 || !slices.Equal(files, []string{"a.txt"}) {
		t.Fatalf("answered with the y too many: %v\n%s", files, p.seen)
	}
	for _, line := range strings.Split(p.seen, "\n") {
		if strings.Contains(line, "; touch c.txt") && !strings.HasPrefix(line, "┆ ") {
			t.Errorf("the terminal broke the line, not kcodex:\n%s", p.seen)
		}
	}
	p.types("y\n")
	p.sees("")
	if files := made(t, p); p.exit != 0 || !slices.Equal(files, []string{"a.txt", "b.txt", "c.txt"}) {
		t.Errorf("exit %d, there are %v\n%s", p.exit, files, p.seen)
	}
}

// TestExecApproveLeft: the user presses Ctrl+C at the question, or does not come
// back to it, or has kcodex in the background: nothing runs.
func TestExecApproveLeft(t *testing.T) {
	touch := modeltest.Calls(shellCall("c1", "touch a.txt", ""))
	for _, tt := range []struct {
		name, line, typed string
		replies           []modeltest.Reply
		exit              int
		sees              string
		reads             string
	}{
		{"Ctrl+C", "$A 做吧", "\x03", []modeltest.Reply{touch}, 1, "turn interrupted\n", ""},
		{"Ctrl+D", "$A 做吧", "\x04", []modeltest.Reply{touch, modeltest.Answer("好。")}, 0, "nobody can answer: the call does not run", "nobody is here to give it"},
		{"nobody comes", "$A -ask-wait 1s 做吧", "", []modeltest.Reply{touch, modeltest.Answer("好。")}, 0, "no answer in time: it does not run", "nobody gave it in 1s"},
		{"in the background", "set -m; $A 做吧 & wait $!; exit $?", "", []modeltest.Reply{touch, modeltest.Answer("好。")}, 0, "kcodex runs in the background of this terminal", "nobody is here to give it"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			api := apitest.New(t, tt.replies...)
			p := atRealTerminal(t, api, tt.line)
			if tt.typed != "" {
				p.sees("> ")
				p.types(tt.typed)
			}
			p.sees("")
			seen := strings.Join(strings.Fields(p.seen), " ")
			if p.exit != tt.exit || !strings.Contains(seen, strings.TrimSpace(tt.sees)) || len(made(t, p)) > 0 {
				t.Errorf("exit %d, there are %v:\n%s", p.exit, made(t, p), p.seen)
			}
			if out := lastRead(api); !strings.Contains(out, tt.reads) {
				t.Errorf("the model reads %s", out)
			}
		})
	}
}
