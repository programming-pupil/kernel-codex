package storetest

import (
	"fmt"
	"slices"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/threadstore"
)

// Lesson 110: who agreed to what.

func init() {
	cases = append(cases, []struct {
		name string
		run  func(*testing.T, threadstore.Store)
	}{{"ApprovalsStay", approvalsStay}}...)
}

// approvalsStay: a turn that is rolled back takes what was said in it along, and not what
// it ran: who let that run, the session still says, and that the turn is gone.
func approvalsStay(t *testing.T, s threadstore.Store) {
	id, th := create(t, s)
	must(t, "Persist", th.Persist())
	for n := 1; n <= 3; n++ {
		Turn(t, th, n, "task_complete")
		turn, call := fmt.Sprint(n), fmt.Sprintf("c%d", n)
		r := approval.Request{Kind: approval.Command, Tool: "exec_command", Text: "touch " + call}
		a := approval.Answer{Decision: approval.Approved, By: approval.ByUser}
		if n == 2 {
			a.Decision, a.Note = approval.Denied, "no"
		}
		must(t, "Append", th.Append(rollout.ApprovalRequested(turn, call+"#1", call, r), rollout.ApprovalResolved(turn, call+"#1", call, r, a)))
	}
	must(t, "Close", th.Close())
	for dropped := range 4 {
		saved, err := s.Load(id)
		must(t, "Load", err)
		var got, want []string
		for _, a := range rollout.Approvals(saved.Lines) {
			got = append(got, fmt.Sprintf("%s %s %s %v", a.Request.Text, a.Decision, a.Note, a.Dropped))
		}
		for n, w := range []string{"touch c1 approved ", "touch c2 denied no", "touch c3 approved "} {
			want = append(want, fmt.Sprintf("%s %v", w, n >= 3-dropped))
		}
		if !slices.Equal(got, want) {
			t.Errorf("rolled back %d:\n%q, want\n%q", dropped, got, want)
		}
		if dropped < 3 {
			_, err := s.Rollback(threadstore.RollbackParams{ID: id, Turns: 1})
			must(t, "Rollback", err)
		}
	}
}
