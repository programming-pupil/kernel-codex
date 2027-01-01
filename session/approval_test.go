package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 110. runner is a tool like exec_command, that runs nothing: it writes
// down what it was to run, and says "ran <cmd>" after as many minutes as the
// command says, if it is a number. draw is one that is asked about if anybody
// is there.
type runner struct {
	dir string
	mu  sync.Mutex
	ran []string
}

type runArgs struct {
	Cmd string `json:"cmd"`
}

func (r *runner) tool(name string, need approval.Need, parallel bool) tools.Tool {
	spec := codexapi.FunctionTool(name, "", json.RawMessage(`{"type":"object","properties":{"cmd":{"type":"string"}},"required":["cmd"],"additionalProperties":false}`))
	t := tools.Tool(needing{tools.New(spec, func(ctx context.Context, a runArgs) (string, error) {
		r.mu.Lock()
		r.ran = append(r.ran, a.Cmd)
		r.mu.Unlock()
		var minutes int
		if _, err := fmt.Sscan(a.Cmd, &minutes); err == nil {
			select {
			case <-time.After(time.Duration(minutes) * time.Minute):
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return "ran " + a.Cmd, nil
	}), r, need})
	if parallel {
		t = tools.Parallel(t)
	}
	return t
}

func (r *runner) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.ran, ", ")
}

type needing struct {
	tools.Tool
	r    *runner
	need approval.Need
}

func (a needing) Approval(_ context.Context, c tools.Call) approval.Request {
	var args runArgs
	_ = json.Unmarshal([]byte(c.Arguments), &args)
	runs, unclear := approval.Programs(a.r.dir, args.Cmd)
	return approval.Request{Need: a.need, Kind: approval.Command, Text: args.Cmd, Dir: a.r.dir, Runs: runs, Unclear: unclear, Once: strings.HasPrefix(args.Cmd, "once")}
}

func runCall(id, cmd string) codexapi.Item {
	b, _ := json.Marshal(runArgs{cmd})
	return modeltest.Call(id, "run", string(b))
}

// openOne is the ID of the question that waits for an answer; "": none does.
func openOne(s *Session) string {
	q, _ := s.OpenApproval()
	return q.ID
}

// approving is a session of m whose user is asked, with run, that runs alone,
// side, which may run beside others, and draw.
func approving(t *testing.T, m model.Model, change ...func(*Config)) (*Session, *runner) {
	t.Helper()
	r := &runner{dir: t.TempDir()}
	cfg := config(m)
	reg := tools.MustRegistry(r.tool("run", approval.Must, false), r.tool("side", approval.Must, true), r.tool("draw", approval.Ask, true))
	cfg.Engine.Tools, cfg.Engine.RunTool, cfg.Engine.RunOutput = reg.Specs(), nil, reg.RunOutput
	cfg.Engine.Parallel, cfg.Engine.FinishesOnCancel, cfg.Engine.Approval = reg.Parallel, reg.FinishesOnCancel, reg.Approval
	cfg.Approvals = ApprovalsAsk
	for _, f := range change {
		f(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(context.Background()) })
	return s, r
}

// askedOf reads events up to the next ApprovalRequested.
func askedOf(t *testing.T, s *Session) (turn string, _ ApprovalRequested) {
	t.Helper()
	for {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case ApprovalRequested:
			return ev.ID, m
		case TurnComplete, TurnAborted:
			t.Fatalf("%s: the turn is over, and nobody was asked", describe(ev))
		}
	}
}

func say(t *testing.T, s *Session, id string, d approval.Decision, note string) {
	t.Helper()
	if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: id, Answer: approval.Answer{Decision: d, Note: note}}); err != nil {
		t.Fatalf("%s to %s: %v", d, id, err)
	}
}

// restOf is what a turn has of asking, a line for each event, up to its end.
func restOf(t *testing.T, s *Session) (log []string) {
	t.Helper()
	for {
		ev := next(t, s)
		if l := approvalLog(ev); l != "" {
			log = append(log, l)
		}
		switch ev.Msg.(type) {
		case TurnComplete, TurnAborted:
			return log
		}
	}
}

func approvalLog(ev Event) string {
	switch m := ev.Msg.(type) {
	case ApprovalRequested:
		return "asked " + m.Text
	case TurnComplete:
		if m.Err != nil {
			return "complete: " + m.Err.Error()
		}
		return "complete"
	case TurnAborted:
		return "aborted"
	case TurnEvent:
		switch e := m.Event.(type) {
		case engine.ApprovalResolved:
			return fmt.Sprintf("%s by %s: %s", e.Decision, e.By, e.Request.Text)
		case engine.ToolStarted:
			return "start " + e.Call.CallID
		case engine.ToolDone:
			return "done " + e.Call.CallID
		case engine.ToolRefused:
			return "refused " + e.Call.CallID
		}
	}
	return ""
}

func wantLog(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
}

// outputOf is what the model reads of a call in the prompt p.
func outputOf(p model.Prompt, callID string) string {
	for _, it := range p.Input {
		if it.IsToolOutput() && it.CallID == callID {
			return it.Output
		}
	}
	return ""
}

func TestApprovalYesAndNo(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(runCall("c1", "touch a"), runCall("c2", "rm b")), modeltest.Answer("好了。"))
	s, r := approving(t, m)
	begin(t, s, "做吧")
	turn, q := askedOf(t, s)
	if q.CallID != "c1" || q.Text != "touch a" || q.Kind != approval.Command || q.Dir != r.dir || q.Tool != "run" || q.Within != 0 || turn == "" {
		t.Errorf("%+v", q)
	}
	if r.all() != "" || openOne(s) != q.ID {
		t.Errorf("ran %q before anybody agreed, open %v", r.all(), openOne(s))
	}
	say(t, s, q.ID, approval.Approved, "")
	_, q2 := askedOf(t, s)
	if q2.ID == q.ID || q2.CallID != "c2" {
		t.Errorf("%+v", q2)
	}
	say(t, s, q2.ID, approval.Denied, "b 留着")
	wantLog(t, restOf(t, s), "denied by user: rm b", "refused c2", "complete")
	if r.all() != "touch a" || openOne(s) != "" {
		t.Errorf("ran %q, open %v", r.all(), openOne(s))
	}
	p := m.Prompts()[1]
	if got := outputOf(p, "c2"); !strings.HasPrefix(got, "The user said no to this command. It did not run.") || !strings.HasSuffix(got, "The user's words: b 留着") {
		t.Errorf("the model reads %q", got)
	}
}

// No, and stop: the turn is over, the call after it is never asked about, and
// the next turn's model reads that the user said no.
func TestApprovalAbort(t *testing.T) {
	for _, tool := range []string{"run", "side"} {
		m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", tool, `{"cmd":"rm a"}`), modeltest.Call("c2", "run", `{"cmd":"rm b"}`)), modeltest.Answer("好。"))
		s, r := approving(t, m)
		begin(t, s, "做吧")
		_, q := askedOf(t, s)
		say(t, s, q.ID, approval.Abort, "先别删")
		wantLog(t, restOf(t, s), "abort by user: rm a", "refused c1", "aborted")
		hears(t, s, "再说")
		p := m.Prompts()[1]
		if got := outputOf(p, "c1"); !strings.HasPrefix(got, "The user said no to this command, and stopped the turn. It did not run.") || !strings.HasSuffix(got, "先别删") {
			t.Errorf("the model reads %q", got)
		}
		if got := outputOf(p, "c2"); got != "aborted before dispatch" && got != "aborted" || r.all() != "" {
			t.Errorf("c2: %q; ran %q", got, r.all())
		}
	}
}

// Between the no that stops the turn and the stop there is a moment. The call keeps its
// place for that long: the one behind it, which needs no asking, does not get its turn.
// The moment is short, so this takes many.
func TestApprovalAbortKeepsItsPlace(t *testing.T) {
	for range 1000 {
		synctest.Test(t, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(runCall("c1", "rm a"), runCall("c2", "rm b"), runCall("c3", "rm a")))
			s, r := approving(t, m)
			begin(t, s, "做吧")
			_, q := askedOf(t, s)
			say(t, s, q.ID, approval.ApprovedForSession, "")
			_, q = askedOf(t, s)
			say(t, s, q.ID, approval.Abort, "")
			for over := false; !over; {
				switch e := next(t, s).Msg.(type) {
				case TurnEvent:
					if refused, ok := e.Event.(engine.ToolRefused); ok && !refused.Stopped {
						t.Fatalf("%s was over before the turn was stopped", refused.Call.CallID)
					}
				case TurnAborted:
					over = true
				}
			}
			if r.all() != "rm a" {
				t.Fatalf("ran %q", r.all())
			}
		})
	}
}

// sideCall is a call that may run beside others.
func sideCall(id, cmd string) codexapi.Item {
	c := runCall(id, cmd)
	c.Name = "side"
	return c
}

// Calls that may run side by side are asked about one after another all the same,
// in the order they came in. The time there is for each runs from when it is asked
// about; the one agreed to runs meanwhile. Stopped, those in line are not asked
// about any more.
func TestApprovalInLine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(sideCall("c1", "1"), sideCall("c2", "rm b"), sideCall("c3", "rm c"), sideCall("c4", "rm d")))
		s, r := approving(t, m, func(c *Config) { c.ApprovalTimeout = 30 * time.Second })
		begin(t, s, "做吧")
		_, q := askedOf(t, s)
		time.Sleep(20 * time.Second)
		if openOne(s) != q.ID || q.CallID != "c1" {
			t.Errorf("open: %q, asked about %s", openOne(s), q.CallID)
		}
		say(t, s, q.ID, approval.Approved, "") // it takes a minute
		_, q = askedOf(t, s)
		if q.CallID != "c2" || time.Until(q.Until) != 30*time.Second {
			t.Errorf("then %s, for %v", q.CallID, time.Until(q.Until))
		}
		_, q = askedOf(t, s) // nobody came to c2
		if q.CallID != "c3" || time.Until(q.Until) != 30*time.Second {
			t.Errorf("then %s, for %v", q.CallID, time.Until(q.Until))
		}
		say(t, s, q.ID, approval.Abort, "")
		log := restOf(t, s)
		log = slices.DeleteFunc(log, func(l string) bool { return l == "refused c2" }) // it may have been read before
		slices.Sort(log[:len(log)-1])
		wantLog(t, log, "abort by user: rm c", "done c1", "refused c3", "refused c4", "aborted")
		if r.all() != "1" || openOne(s) != "" {
			t.Errorf("ran %q, open %q", r.all(), openOne(s))
		}
	})
}

// From now on: the same again is not asked about, in this turn and the next, and
// what stood in line goes on; anything else is. Each is told of, with who said so.
func TestApprovalForSession(t *testing.T) {
	side := sideCall
	m := modeltest.New(t, modeltest.Calls(side("c1", "go test"), side("c2", "go test"), side("c3", "go vet"), side("c4", " go test ")), modeltest.Answer("好了。"),
		modeltest.Calls(side("c5", "go test"), runCall("c6", "go test")), modeltest.Answer("好了。"))
	s, r := approving(t, m)
	begin(t, s, "测一下")
	_, q := askedOf(t, s)
	say(t, s, q.ID, approval.ApprovedForSession, "")
	var before []string // the question about go vet
	for q.CallID != "c3" {
		ev := next(t, s)
		before = append(before, approvalLog(ev))
		if m, ok := ev.Msg.(ApprovalRequested); ok {
			q = m
			break
		}
	}
	if q.CallID != "c3" {
		t.Errorf("asked about %s", q.CallID)
	}
	say(t, s, q.ID, approval.Denied, "")
	log := append(before, restOf(t, s)...)
	if n := slices.Index(log, "denied by user: go vet"); n < 0 || !slices.Contains(log, "approved by session: go test") || !slices.Contains(log, "approved by session:  go test ") || !slices.Contains(log, "start c4") {
		t.Errorf("%q", log)
	}
	begin(t, s, "再测一下")
	_, q = askedOf(t, s) // another tool is another thing
	if q.CallID != "c6" {
		t.Errorf("asked about %s", q.CallID)
	}
	say(t, s, q.ID, approval.Denied, "")
	restOf(t, s)
	if got := strings.Count(r.all(), "go test"); got != 4 {
		t.Errorf("ran %q", r.all())
	}
}

// Who is there to ask, the policy, and what the call is: what becomes of it.
func TestApprovalPolicies(t *testing.T) {
	const runs, refused = "start c1, done c1", "refused c1"
	for _, tt := range []struct {
		approvals Approvals
		policy    string
		tool      string
		want      string
	}{
		{ApprovalsOff, ApprovalUntrusted, "run", runs},
		{ApprovalsOff, ApprovalOnRequest, "run", runs},
		{ApprovalsOff, ApprovalNever, "run", runs},
		{ApprovalsAsk, ApprovalUntrusted, "run", "asked x"},
		{ApprovalsAsk, ApprovalOnRequest, "run", "asked x"},
		{ApprovalsAsk, "", "run", "asked x"},
		{ApprovalsAsk, ApprovalNever, "run", "denied by policy: x, " + refused},
		{ApprovalsNobody, ApprovalUntrusted, "run", "denied by nobody: x, " + refused},
		{ApprovalsNobody, ApprovalOnRequest, "run", "denied by nobody: x, " + refused},
		{ApprovalsNobody, ApprovalNever, "run", "denied by policy: x, " + refused},
		{ApprovalsAsk, ApprovalOnRequest, "draw", "asked x"},
		{ApprovalsAsk, ApprovalNever, "draw", runs},
		{ApprovalsNobody, ApprovalOnRequest, "draw", runs},
		{ApprovalsOff, ApprovalOnRequest, "draw", runs},
	} {
		synctest.Test(t, func(t *testing.T) {
			m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
				if n == 1 {
					return modeltest.Calls(modeltest.Call("c1", tt.tool, `{"cmd":"x"}`))
				}
				return modeltest.Answer("好了。")
			})
			s, r := approving(t, m, func(c *Config) { c.Approvals, c.Approval = tt.approvals, tt.policy })
			begin(t, s, "做吧")
			var log []string
			for {
				l := approvalLog(next(t, s))
				if l == "" {
					continue
				}
				if l == "complete" {
					break
				}
				log = append(log, l)
				if l == "asked x" {
					break
				}
			}
			if got := strings.Join(log, ", "); got != tt.want {
				t.Errorf("%v, policy %q, %s: %s, want %s", tt.approvals, tt.policy, tt.tool, got, tt.want)
			}
			if (r.all() != "") != (tt.want == runs) {
				t.Errorf("%v, policy %q, %s: ran %q", tt.approvals, tt.policy, tt.tool, r.all())
			}
			if strings.HasPrefix(tt.want, "denied") {
				if got := outputOf(m.Prompts()[1], "c1"); !strings.Contains(got, "Nobody said no") {
					t.Errorf("the model reads %q", got)
				}
			}
		})
	}
}

// Nobody answers: past the time the call does not run, and the turn goes on. An
// answer that comes then is for nobody, not even for the next question about the
// same call.
func TestApprovalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := modeltest.New(t, modeltest.Calls(runCall("c1", "rm a")), modeltest.Calls(runCall("c1b", "rm a")), modeltest.Answer("好了。"))
		s, r := approving(t, m, func(c *Config) { c.ApprovalTimeout = 30 * time.Second })
		begin(t, s, "做吧")
		_, q := askedOf(t, s)
		if q.Within != 30*time.Second || time.Until(q.Until) != 30*time.Second {
			t.Errorf("%v, until %v", q.Within, q.Until)
		}
		_, q2 := askedOf(t, s) // the first one is over
		if got := outputOf(m.Prompts()[1], "c1"); !strings.Contains(got, "nobody gave it in 30s, so it did not run") {
			t.Errorf("the model reads %q", got)
		}
		err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: approval.Answer{Decision: approval.Approved}})
		if !errors.Is(err, ErrNotWaiting) || q2.ID == q.ID {
			t.Errorf("late: %v", err)
		}
		synctest.Wait()
		if r.all() != "" || openOne(s) == "" {
			t.Errorf("ran %q, open %v", r.all(), openOne(s))
		}
		say(t, s, q2.ID, approval.Approved, "")
		wantLog(t, restOf(t, s), "approved by user: rm a", "start c1b", "done c1b", "complete")
	})
}

// Stopped, or closed, while the user thinks: nothing ran, the answer is too late.
func TestApprovalStopped(t *testing.T) {
	for _, how := range []string{"interrupt", "shutdown"} {
		synctest.Test(t, func(t *testing.T) {
			m := modeltest.NewFunc(t, func(n int, _ model.Prompt) modeltest.Reply {
				if n == 1 {
					return modeltest.Calls(runCall("c1", "rm a"))
				}
				return modeltest.Answer("好了。")
			})
			s, r := approving(t, m)
			begin(t, s, "做吧")
			_, q := askedOf(t, s)
			time.Sleep(time.Hour)
			if how == "shutdown" {
				_ = s.ShutdownAndWait(t.Context())
			} else if _, err := s.Submit(t.Context(), Interrupt{}); err != nil {
				t.Fatal(err)
			}
			wantLog(t, restOf(t, s), "abort by stop: rm a", "refused c1", "aborted")
			err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: approval.Answer{Decision: approval.Approved}})
			if err == nil || r.all() != "" {
				t.Errorf("%s: a late answer: %v; ran %q", how, err, r.all())
			}
			if how == "interrupt" {
				hears(t, s, "再说")
				if got := outputOf(m.Prompts()[1], "c1"); got != "aborted by user before anyone agreed to this command: it did not run" {
					t.Errorf("the model reads %q", got)
				}
			}
		})
	}
}

// The policy is changed while a call waits: it waits on, as the turn it is in
// goes by the policy it started with. The next turn goes by the new one.
func TestApprovalPolicyChanged(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(runCall("c1", "touch a")), modeltest.Calls(runCall("c2", "touch b")), modeltest.Answer("好了。"),
		modeltest.Calls(runCall("c3", "touch c")), modeltest.Answer("好了。"))
	s, r := approving(t, m)
	begin(t, s, "做吧")
	_, q := askedOf(t, s)
	if _, err := s.UpdateSettings(t.Context(), SettingsUpdate{Approval: Value(ApprovalNever)}); err != nil {
		t.Fatal(err)
	}
	if openOne(s) == "" {
		t.Error("it does not wait any more")
	}
	say(t, s, q.ID, approval.Approved, "")
	_, q = askedOf(t, s)
	say(t, s, q.ID, approval.Approved, "")
	restOf(t, s)
	begin(t, s, "再来")
	wantLog(t, restOf(t, s), "denied by policy: touch c", "refused c3", "complete")
	if r.all() != "touch a, touch b" {
		t.Errorf("ran %q", r.all())
	}
}

// What is no answer is refused, and the call waits on.
func TestApprovalBadAnswer(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(runCall("c1", "once")), modeltest.Answer("好了。"))
	s, _ := approving(t, m)
	begin(t, s, "做吧")
	_, q := askedOf(t, s)
	for _, a := range []approval.Answer{{}, {Decision: "yes"}, {Decision: approval.ApprovedForSession}, // for this one, from now on is not to be had
		{Decision: approval.Approved, By: approval.BySession}, {Decision: approval.Approved, By: approval.ByNobody}, {Decision: approval.Approved, By: "a passer-by"}} {
		if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: a}); !errors.Is(err, ErrDecision) {
			t.Errorf("%+v: %v", a, err)
		}
	}
	if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: "c1", Answer: approval.Answer{Decision: approval.Approved}}); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("a call's id: %v", err)
	}
	say(t, s, q.ID, approval.Denied, "")
	wantLog(t, restOf(t, s), "denied by user: once", "refused c1", "complete")
}

// The user agreed to "sh fix.sh" for the session, and the file is another by now:
// they are asked again, and told why. So they are if it is written anew while
// they read the question.
func TestApprovalFileChanged(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(runCall("c1", "sh fix.sh")), modeltest.Calls(runCall("c2", "sh fix.sh")), modeltest.Calls(runCall("c3", "sh fix.sh")), modeltest.Answer("好了。"))
	s, r := approving(t, m)
	fix := filepath.Join(r.dir, "fix.sh")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(fix, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("echo 1\n")
	begin(t, s, "做吧")
	_, q := askedOf(t, s)
	if len(q.Runs) != 1 || q.Changed != nil {
		t.Errorf("%+v", q)
	}
	write("echo 2\n")
	say(t, s, q.ID, approval.ApprovedForSession, "") // to what it was
	first := q.ID
	_, q = askedOf(t, s)
	if q.CallID != "c1" || !slices.Equal(q.Changed, []string{fix}) {
		t.Errorf("%+v", q)
	}
	// Another yes to the first question is none to this one, though it is the same call.
	if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: first, Answer: approval.Answer{Decision: approval.Approved}}); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("an answer to %s, with %s open: %v", first, q.ID, err)
	}
	say(t, s, q.ID, approval.ApprovedForSession, "")
	for {
		if l := approvalLog(next(t, s)); l == "done c2" { // not asked about
			break
		} else if strings.HasPrefix(l, "asked") {
			t.Fatal(l)
		}
		if r.all() == "sh fix.sh" {
			continue
		}
	}
	// The third may have been let through before this is written: then there is
	// nothing to see, and the test says nothing.
	write("echo 3\n")
	for {
		ev := next(t, s)
		if m, ok := ev.Msg.(ApprovalRequested); ok {
			if !slices.Equal(m.Changed, []string{fix}) {
				t.Errorf("%+v", m)
			}
			say(t, s, m.ID, approval.Denied, "")
		}
		if _, ok := ev.Msg.(TurnComplete); ok {
			break
		}
	}
}

// What a call left without a result reads as, in a session read back.
func TestNotRun(t *testing.T) {
	at := time.Now()
	command := approval.Request{Kind: approval.Command, Text: "make"}
	of := func(r approval.Request, script string) approval.Request { r.Script = script; return r }
	yes, no := approval.Answer{Decision: approval.Approved, By: approval.ByUser}, approval.Answer{Decision: approval.Denied, By: approval.ByUser}
	all := []rollout.Approval{
		{CallID: "ran", Request: command, Asked: at, Decided: at, Answer: yes},
		{CallID: "changed", Request: command, Asked: at, Decided: at, Answer: yes}, {CallID: "changed", Request: command, Asked: at},
		{CallID: "no", Request: command, Asked: at, Decided: at, Answer: no},
		{CallID: "waits", Request: command, Asked: at},
		{CallID: "s1-1", Request: of(command, "s1"), Asked: at, Decided: at, Answer: yes}, {CallID: "s1-2", Request: of(command, "s1"), Asked: at},
		{CallID: "s2-1", Request: of(command, "s2"), Asked: at, Decided: at, Answer: no},
	}
	for id, want := range map[string]string{
		"ran": "", "never asked about": "", "s2": "", // it ran, or began to
		"changed": "kcodex ended before anyone agreed to this command: it did not run", "waits": "kcodex ended before anyone agreed to this command: it did not run",
		"no": no.Refusal(command),
		"s1": "aborted: a call this script had made waited for somebody to agree to it, and did not run. What the script did before is done",
	} {
		if got := notRun(all, id); got != want {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// A patch of two files is covered once both were agreed to, in one answer or two.
func TestApprovalOfFiles(t *testing.T) {
	patch := func(files ...string) approval.Request { return approval.Request{Kind: approval.Patch, Paths: files} }
	p := &consents{allowed: map[string]bool{patch("/w/a.go").Keys()[0]: true}}
	if !p.covers(patch("/w/a.go")) || p.covers(patch("/w/a.go", "/etc/hosts")) || p.covers(patch("/etc/hosts", "/w/a.go")) || p.covers(patch()) {
		t.Error("it covers what nobody agreed to, or not what they did")
	}
	p.allowed[patch("/etc/hosts").Keys()[0]] = true
	if !p.covers(patch("/w/a.go", "/etc/hosts")) {
		t.Error("both were agreed to")
	}
}

// Who let what run is in the file, and a session read back knows of a call
// nobody agreed to that it did not run.
func TestApprovalInFile(t *testing.T) {
	dir := t.TempDir()
	m := modeltest.New(t, modeltest.Calls(runCall("c1", "touch a")), modeltest.Calls(runCall("c2", "touch a"), runCall("c3", "rm b")), modeltest.Calls(runCall("c4", "rm c")))
	rec := newRollout(t, dir, nil)
	s, r := approving(t, m, func(c *Config) { c.Rollout = rec })
	begin(t, s, "做吧")
	_, q := askedOf(t, s)
	say(t, s, q.ID, approval.ApprovedForSession, "")
	_, q = askedOf(t, s)
	say(t, s, q.ID, approval.Denied, "不行")
	askedOf(t, s)
	if err := rec.Flush(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(rec.Path()) // as it is while the user thinks: the machine goes down
	if err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(t.TempDir(), filepath.Base(rec.Path()))
	if err := os.WriteFile(gone, b, 0o600); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(gone)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, a := range rollout.Approvals(saved.Lines) {
		got = append(got, fmt.Sprintf("%s %s: %q by %q %s asked %v decided %v", a.CallID, a.Request.Text, a.Decision, a.By, a.Note, !a.Asked.IsZero(), !a.Decided.IsZero()))
	}
	wantLog(t, got, `c1 touch a: "approved_for_session" by "user"  asked true decided true`,
		`c2 touch a: "approved" by "session"  asked false decided true`,
		`c3 rm b: "denied" by "user" 不行 asked true decided true`,
		`c4 rm c: "" by ""  asked true decided false`)
	back := Restore(saved)
	last := back.items[len(back.items)-1]
	if last.CallID != "c4" || last.Output != "kcodex ended before anyone agreed to this command: it did not run" || !slices.Equal(back.Aborted(), []string{"c4"}) {
		t.Errorf("the model reads %+v", last)
	}
	// Resumed, it agrees to nothing any more.
	s2, r2 := approving(t, modeltest.New(t, modeltest.Calls(runCall("c5", "touch a")), modeltest.Answer("好了。")), func(c *Config) { c.Restored = back })
	r2.dir = r.dir
	begin(t, s2, "接着做")
	_, q = askedOf(t, s2)
	if q.Text != "touch a" {
		t.Errorf("%+v", q)
	}
	say(t, s2, q.ID, approval.Denied, "")
	restOf(t, s2)
}
