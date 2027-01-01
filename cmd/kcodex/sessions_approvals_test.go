package main

import (
	"bytes"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// TestSessionsApprovals: what the user said at the terminal, the session's file
// has, with whoever said it when it was not they.
func TestSessionsApprovals(t *testing.T) {
	long := "echo " + strings.Repeat("1234567890", 20) + "; echo end"
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "echo a\recho b", "")), modeltest.Calls(shellCall("c2", "echo c", "")), modeltest.Calls(shellCall("c3", "echo c", "")),
		modeltest.Calls(shellCall("c4", long, "")), modeltest.Answer("好了。"))
	code, screen, _ := approving(t, m, "y\na\nn, 太长\n")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, screen)
	}
	var list, out, errs bytes.Buffer
	if code := run([]string{"sessions", "list"}, &list, &errs); code != 0 {
		t.Fatal(errs.String())
	}
	id := strings.Fields(list.String())[0]
	for _, full := range []bool{false, true} {
		out.Reset()
		args := []string{"sessions", "approvals", id}
		if full {
			args = []string{"sessions", "approvals", "-full", id}
		}
		if code := run(args, &out, &errs); code != 0 {
			t.Fatal(errs.String())
		}
		got := regexp.MustCompile(`(?m)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d  turn \S+  `).ReplaceAllString(out.String(), "")
		got = regexp.MustCompile(`, in /\S+`).ReplaceAllString(got, ", in /w")
		want := "session " + id + "\n" +
			"\nyes, said the user after 0s\n  echo a‹cr›echo b\n  exec_command, in /w\n" +
			"\nyes, and each time, said the user after 0s\n  echo c\n  exec_command, in /w\n" +
			"\nyes: the user had agreed to it before\n  echo c\n  exec_command, in /w\n" +
			"\nno, said the user after 0s: 太长\n  " + long[:160] + "… (55 more: -full)\n  exec_command, in /w\n"
		if full {
			i := strings.LastIndex(got, "\nno, said")
			if !strings.Contains(got[i:], "\n│ echo 12345") || !strings.Contains(got[i:], "\n┆ ") || !strings.Contains(got[i:], "; echo end\n") {
				t.Errorf("-full: %s", got)
			}
		} else if got != want {
			t.Errorf("got\n%s\nwant\n%s", got, want)
		}
	}
}

// TestApprovalRolledBack: the turn is gone, and what ran in it is not.
func TestApprovalRolledBack(t *testing.T) {
	a := rollout.Approval{TurnID: "t1", Request: approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "rm a"}, Decided: time.Now(), Answer: approval.Answer{Decision: approval.Approved, By: approval.ByUser}}
	for _, dropped := range []bool{false, true} {
		var out bytes.Buffer
		a.Dropped = dropped
		printApproval(&out, a, false)
		if got := out.String(); strings.Contains(got, "turn t1 (rolled back)  yes") != dropped || !strings.Contains(got, "\n  rm a\n") {
			t.Errorf("dropped %v: %s", dropped, got)
		}
	}
}

// TestWhatWasSaid: who said it, if it was not the user, and what is no answer.
func TestWhatWasSaid(t *testing.T) {
	at := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	for want, a := range map[string]rollout.Approval{
		"no: the approval policy was never":                                 {Decided: at, Answer: approval.Answer{Decision: approval.Denied, By: approval.ByPolicy}},
		"no: nobody was there to ask":                                       {Decided: at, Answer: approval.Answer{Decision: approval.Denied, By: approval.ByNobody}},
		"no: nobody answered after 2m0s":                                    {Asked: at, Decided: at, Answer: approval.Answer{Decision: approval.Denied, By: approval.ByTimeout, After: 2 * time.Minute}},
		"not decided, and not run: the turn was stopped after 3s":           {Asked: at, Decided: at, Answer: approval.Answer{Decision: approval.Abort, By: approval.ByStop, After: 3 * time.Second}},
		"not decided, and not run: kcodex was gone before anybody answered": {Asked: at},
		"no, and stop, said the user after 1s: 我来‹esc›[2K":                  {Asked: at, Decided: at, Answer: approval.Answer{Decision: approval.Abort, By: approval.ByUser, Note: "我来\x1b[2K", After: time.Second}},
	} {
		if got := whatWasSaid(a); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
