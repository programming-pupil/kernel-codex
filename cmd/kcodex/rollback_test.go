package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// typed is what the user typed in a request, in order: its messages
// from the user, but those kcodex adds (<environment_context>, ...).
func typed(p model.Prompt) []string {
	var w []string
	for _, it := range p.Input {
		if it.Type == "message" && it.Role == "user" && !strings.HasPrefix(it.Content[0].Text, "<") {
			w = append(w, it.Content[0].Text)
		}
	}
	return w
}

// TestSessionsRollback: kcodex sessions rollback drops the last turn, or
// those from a turn on, of a session given by id or title, and says
// which; exec resume goes on from the turn before them. What it cannot
// drop it refuses.
func TestSessionsRollback(t *testing.T) {
	home := configHome(t, "", "")
	m := modeltest.New(t, modeltest.Answer("一。"), modeltest.Answer("二。"), modeltest.Answer("三。"),
		modeltest.Answer("改过的三。"))
	useModel(t, m)
	workDir(t)
	id, _ := execRun(t, "第一轮")
	execRun(t, "resume", id, "第二轮")
	execRun(t, "resume", id, "第三轮")
	store, err := threadstore.NewLocal(filepath.Join(home, rollout.SubDir), threadstore.LocalOptions{})
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Load(id)
	if err != nil {
		t.Fatal(err)
	}
	turns := threadstore.TurnStarts(saved.Lines)
	if len(turns) != 3 {
		t.Fatalf("%d turns, want 3", len(turns))
	}

	for _, c := range []struct {
		args []string
		code int
		says string
	}{
		{[]string{"rollback"}, 2, "Usage: kcodex sessions"},
		{[]string{"rollback", "-turns", "1", "-before", turns[1].ID, id}, 2, "not both"},
		{[]string{"rollback", "-turns", "-1", id}, 2, "not both"},
		{[]string{"rollback", "-turns", "4", id}, 1, "fewer turns: 4 to drop, it has 3"},
		{[]string{"rollback", "-before", "99", id}, 1, "no such turn: 99"},
		{[]string{"rollback", "没有这个会话"}, 1, "No active session found matching '没有这个会话'."},
	} {
		if code, _, errOut := sessionsRun(c.args...); code != c.code || !strings.Contains(errOut, c.says) {
			t.Errorf("sessions %q: exit %d, %q; want %d, saying %q", c.args, code, firstLine(errOut), c.code, c.says)
		}
	}

	code, out, errOut := sessionsRun("rollback", id)
	want := fmt.Sprintf("Rolled back session %s: dropped 1 of its 3 turns.\n  turn %s  第三轮\nWhat they did to your files stays done.\n", id, turns[2].ID)
	if code != 0 || out != want || errOut != "" {
		t.Errorf("rollback: exit %d\n%s%s\nwant\n%s", code, out, errOut, want)
	}
	execRun(t, "resume", id, "改问第三轮")
	ps := m.Prompts()
	if got := typed(ps[len(ps)-1]); !slices.Equal(got, []string{"第一轮", "第二轮", "改问第三轮"}) {
		t.Errorf("exec resume after it said %q", got)
	}

	code, out, _ = sessionsRun("rollback", "-before", turns[1].ID, "第一轮") // by its title
	if code != 0 || !strings.Contains(out, "dropped 2 of its 3 turns.\n  turn "+turns[1].ID+"  第二轮\n") || !strings.Contains(out, "  改问第三轮\n") {
		t.Errorf("rollback -before %s, by title: exit %d\n%s", turns[1].ID, code, out)
	}
	if saved, err = store.Load(id); err != nil || len(threadstore.TurnStarts(saved.Lines)) != 1 {
		t.Errorf("after it: %v, %d turns; want 1", err, len(threadstore.TurnStarts(saved.Lines)))
	}
	code, out, _ = sessionsRun("list")
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, id) {
		t.Errorf("list: %d\n%s; want the session, once", code, out)
	}
}
