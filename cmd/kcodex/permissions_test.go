package main

import (
	"bytes"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 113.

// toldRuns is what the request p makes has kcodex say of what runs.
func toldRuns(t *testing.T, p model.Prompt) (says []string) {
	t.Helper()
	for s := range fragment.Said(inputOf(t, p), fragment.Permissions) {
		says = append(says, s)
	}
	return says
}

// TestExecPermissions: what the user agreed to from now on, the model reads in the next
// request, as it has to write it; then it runs, and nobody is asked. A session gone on
// with has agreed to nothing: the model reads that too. What it is told is what
// debug prompt-input shows.
func TestExecPermissions(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "touch c.txt", "")), modeltest.Calls(shellCall("c2", "touch c.txt", "")), modeltest.Answer("好了。"))
	code, screen, _ := approving(t, m, "a\n")
	if code != 0 || strings.Count(screen, "may this command run?") != 1 {
		t.Fatalf("exit %d:\n%s", code, screen)
	}
	p := m.Prompts()
	if got := toldRuns(t, p[0]); len(got) != 1 || !strings.Contains(got[0], "says yes or no") || strings.Contains(got[0], "touch") {
		t.Errorf("at first it is told %q", got)
	}
	got := toldRuns(t, p[1])
	if len(got) != 2 || !regexp.MustCompile(`(?s)has agreed to this too.*\n- "touch c\.txt" in "[^"]+"\n`).MatchString(got[1]) {
		t.Errorf("then it is told %q", got)
	}
	if again := toldRuns(t, p[2]); len(again) != 2 {
		t.Errorf("and once more: %q", again)
	}

	id := strings.TrimSuffix(strings.TrimPrefix(regexp.MustCompile(`rollout-.*\.jsonl`).FindString(strings.Join(slices.Sorted(maps.Keys(filesIn(t, os.Getenv("KCODEX_HOME")))), "\n")), "rollout-"), ".jsonl")
	id = id[len("2006-01-02T15-04-05-"):]
	for _, tt := range []struct {
		args []string
		want []string // in what the last says
	}{
		{nil, []string{"This is how it is now", "says yes or no"}},
		{[]string{"-c", `approval_policy="never"`}, []string{"This is how it is now", "policy is never", "    | approval_policy, flags"}},
		{[]string{"-yolo"}, []string{"Every call runs at once now"}},
		{[]string{"-c", "include_permissions_instructions=false"}, []string{"is not said here"}},
	} {
		var stdout, stderr bytes.Buffer
		if code := run(append(append([]string{"debug", "prompt-input", "-blocks", "-resume", id}, tt.args...), "在吗"), &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit %d: %s", tt.args, code, stderr.String())
		}
		blocks := strings.Split(stdout.String(), "\n\n")
		said := ""
		for _, b := range blocks {
			if strings.Contains(firstLine(b), "kcodex: permissions") {
				said = b
			}
		}
		for _, w := range tt.want {
			if !strings.Contains(said, w) {
				t.Errorf("%q: no %q in\n%s", tt.args, w, stdout.String())
			}
		}
		if strings.Contains(said, "touch c.txt") {
			t.Errorf("%q: still agreed to:\n%s", tt.args, said)
		}
	}
}
