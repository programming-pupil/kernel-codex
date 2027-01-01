package session

import (
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// scripting is approving, with exec and wait.
func scripting(t *testing.T, m *modeltest.Model, change ...func(*Config)) (*Session, *runner) {
	t.Helper()
	var r *runner
	s, _ := approving(t, m, func(c *Config) {
		r = &runner{dir: t.TempDir()}
		reg := tools.MustRegistry(tools.CodeMode(), tools.CodeModeWait(), r.tool("run", approval.Must, false), r.tool("side", approval.Must, true))
		c.Engine.Tools, c.Engine.RunOutput, c.Engine.MakesCalls = reg.Specs(), reg.RunOutput, reg.MakesCalls
		c.Engine.Parallel, c.Engine.FinishesOnCancel, c.Engine.Approval = reg.Parallel, reg.FinishesOnCancel, reg.Approval
		for _, f := range change {
			f(c)
		}
	})
	return s, r
}

func scriptCall(id, code string) codexapi.Item {
	return codexapi.Item{Type: "custom_tool_call", CallID: id, Name: "exec", Input: code}
}

// A script's calls are asked about one by one. The time the user takes is not the
// script's: exec does not come back to say that it runs on, and the model does
// not ask after it again and again.
func TestApprovalInScript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(scriptCall("c1", `
			for (const cmd of ["touch a", "rm b", "touch c"]) {
				try { text((await tools.run({cmd})).output ?? cmd + " ok") } catch (e) { text(cmd + ": " + String(e).slice(0, 40)) }
			}`)), modeltest.Answer("好了。"))
		s, _ := scripting(t, m)
		begin(t, s, "做吧")
		for _, want := range []string{"touch a", "rm b", "touch c"} {
			_, q := askedOf(t, s)
			if q.Text != want || q.Script != "c1" || !strings.HasPrefix(q.CallID, "c1-") {
				t.Errorf("%+v", q)
			}
			time.Sleep(20 * time.Minute)
			d := approval.Approved
			if want == "rm b" {
				d = approval.Denied
			}
			say(t, s, q.ID, d, "")
		}
		wantLog(t, restOf(t, s), "approved by user: touch c", "start c1-3", "done c1-3", "done c1", "complete")
		if got := outputOf(m.Prompts()[1], "c1"); !strings.Contains(got, "Script completed") || !strings.Contains(got, "rm b: ") || !strings.Contains(got, "said no") {
			t.Errorf("the model reads %q", got)
		}
	})
}

// The script itself is at work for a minute after the user agreed: it hands back
// after ten seconds of that, however long they thought. Its turn is over then. Its
// next call waits for a turn to run (Lesson 72), any turn, and is asked about as
// one of its own; that the turn ends does not take the question away. A no that
// stops the turn stops the script.
func TestApprovalOfLateScript(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(scriptCall("c1", `await tools.run({cmd: "1"}); await tools.run({cmd: "rm b"}); await tools.run({cmd: "rm c"}); await tools.run({cmd: "rm d"})`)), modeltest.Answer("在跑。"),
			modeltest.Answer("嗯。"), modeltest.Answer("嗯嗯。"))
		s, r := scripting(t, m)
		begin(t, s, "做吧")
		turn, q := askedOf(t, s)
		time.Sleep(time.Hour)
		at := time.Now()
		say(t, s, q.ID, approval.Approved, "")
		wantLog(t, restOf(t, s), "approved by user: 1", "start c1-1", "done c1", "complete")
		if took := time.Since(at); took < 10*time.Second || took > 12*time.Second {
			t.Errorf("exec came back after %v", took)
		}
		time.Sleep(time.Minute)
		// during is what is asked about in a turn, which goes on to its end.
		during := func(want string) (q ApprovalRequested) {
			t.Helper()
			begin(t, s, "怎么样了")
			for over := false; !over || q.ID == ""; {
				ev := next(t, s)
				switch m := ev.Msg.(type) {
				case ApprovalRequested:
					if q = m; ev.ID != turn || q.Text != want || q.Script != "c1" {
						t.Errorf("%s: %+v, want %s of turn %s", ev.ID, q, want, turn)
					}
				case TurnComplete:
					over = true
				}
			}
			return q
		}
		say(t, s, during("rm b").ID, approval.Approved, "") // no turn runs
		time.Sleep(time.Second)
		if r.all() != "1, rm b" {
			t.Errorf("ran %q", r.all())
		}
		q = during("rm c")
		if openOne(s) != q.ID {
			t.Errorf("open: %v", openOne(s))
		}
		say(t, s, q.ID, approval.Abort, "")
		time.Sleep(time.Second)
		if n := s.RunningScripts(); len(n) != 0 || r.all() != "1, rm b" || openOne(s) != "" {
			t.Errorf("runs on: %v; ran %q; open %v", n, r.all(), openOne(s))
		}
	})
}

// The session is closed while a script whose turn is over waits for the user: what became of
// the question is in the file, which is closed after it. The turn goes on until the user is
// asked: once it is over, the script's call would wait for the next one (engine.Floor).
func TestApprovalOfAScriptClosed(t *testing.T) {
	for range 20 {
		g := modeltest.NewGate()
		m := modeltest.New(t, modeltest.Calls(scriptCall("c1", `yield_control(); await tools.run({cmd: "rm b"})`)), modeltest.Answer("在跑。").Hold(0, g))
		rec := newRollout(t, t.TempDir(), nil)
		s, _ := scripting(t, m, func(c *Config) { c.Rollout = rec })
		begin(t, s, "做吧")
		askedOf(t, s)
		g.Open()
		for over := false; !over; {
			_, over = next(t, s).Msg.(TurnComplete)
		}
		if err := s.ShutdownAndWait(t.Context()); err != nil {
			t.Fatal(err)
		}
		saved, err := rollout.Load(rec.Path())
		if err != nil {
			t.Fatal(err)
		}
		if all := rollout.Approvals(saved.Lines); len(all) != 1 || all[0].By != approval.ByStop || all[0].Decided.IsZero() {
			t.Fatalf("%+v", all)
		}
	}
}

// Something comes in while the user is asked: with a script the model gets to
// read it, and the question stays; with a call of its own, it waits for the call.
func TestApprovalAndSteer(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(scriptCall("c1", `await tools.run({cmd: "rm b"})`)), modeltest.Answer("好的，不删了？"))
		s, r := scripting(t, m)
		begin(t, s, "做吧")
		turn, q := askedOf(t, s)
		if _, err := s.Steer(t.Context(), "等等", turn); err != nil {
			t.Fatal(err)
		}
		wantLog(t, restOf(t, s), "done c1", "complete")
		say(t, s, q.ID, approval.Denied, "")
		synctest.Wait()
		if r.all() != "" {
			t.Errorf("ran %q", r.all())
		}
	})
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(runCall("c1", "rm b"), runCall("c2", "rm c")), modeltest.Answer("好的。"))
		s, r := approving(t, m, func(c *Config) { c.InstantInterrupt = true })
		begin(t, s, "做吧")
		turn, q := askedOf(t, s)
		if _, err := s.Steer(t.Context(), "等等", turn); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		say(t, s, q.ID, approval.Denied, "")
		_, q = askedOf(t, s) // it was asked for before the user spoke
		say(t, s, q.ID, approval.Denied, "")
		wantLog(t, restOf(t, s), "denied by user: rm c", "refused c2", "complete")
		if p := m.Prompts()[1].Input; r.all() != "" || textOf(p[len(p)-1]) != "等等" {
			t.Errorf("ran %q; the model reads last %q", r.all(), textOf(p[len(p)-1]))
		}
	})
}
