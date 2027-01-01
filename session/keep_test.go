package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/remember"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 116: yes from now on, which the next session knows of as well.

func keeperAt(t *testing.T, path string) *remember.File {
	t.Helper()
	f, err := remember.Open(path, "/work/shop")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// settled reads events up to the end of the turn, or the next question: what was decided, in
// order, and who by.
func settled(t *testing.T, s *Session) (log []string, warned string, q ApprovalRequested, last approval.Answer) {
	t.Helper()
	for {
		ev := next(t, s)
		switch m := ev.Msg.(type) {
		case ApprovalRequested:
			return log, warned, m, last
		case TurnComplete, TurnAborted:
			return log, warned, q, last
		case TurnEvent:
			switch e := m.Event.(type) {
			case engine.ApprovalResolved:
				log, last = append(log, approvalLog(ev)), e.Answer
			case engine.Warning:
				warned += e.Message
			}
		}
	}
}

// inLine waits until n calls stand in line: what comes later is looked at later.
func inLine(t *testing.T, s *Session, n int) {
	t.Helper()
	for range 6000 {
		s.approvals.line.mu.Lock()
		got := len(s.approvals.line.places)
		s.approvals.line.mu.Unlock()
		if got == n {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("there are never %d in line", n)
}

func TestFromNowOn(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saved", "shop.rules")
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch b.txt"), execCall(t, "c2", "touch c.txt && mkdir d"), execCall(t, "c3", "touch c.txt"), execCall(t, "c4", "touch ../e.txt")),
		modeltest.Calls(execCall(t, "c5", "touch f.txt | tail -n 1")), modeltest.Answer("好了。"))
	rec := newRollout(t, t.TempDir(), nil)
	keeper := keeperAt(t, path)
	s, dir := shelled(t, m, func(c *Config) { c.Remember, c.Rollout = keeper, rec })
	begin(t, s, "建文件")
	_, _, q, _ := settled(t, s)
	if q.CallID != "c1" || len(q.Keep) != 1 || !slices.Equal(q.Keep[0].Words, []string{"touch"}) || q.Keep[0].As != "touch docs/note.txt" || q.Keep[0].Not != "rm a.txt" {
		t.Fatalf("asked %s, and would keep %+v", q.CallID, q.Keep)
	}
	inLine(t, s, 4)
	say(t, s, q.ID, approval.ApprovedFromNowOn, "")
	log, warned, q, _ := settled(t, s)
	wantLog(t, log, "approved_from_now_on by user: touch b.txt")
	// It is asked about what it was before, touch too; c3 waits behind it.
	if q.CallID != "c2" || len(q.Keep) != 2 || warned != "" {
		t.Errorf("then %s, and would keep %+v; warned %q", q.CallID, q.Keep, warned)
	}
	say(t, s, q.ID, approval.Denied, "")
	log, _, q, _ = settled(t, s)
	wantLog(t, log, "denied by user: touch c.txt && mkdir d", "approved by rule: touch c.txt")
	if q.CallID != "c4" || q.Keep != nil || q.NoKeep != "../e.txt is outside of where you work" {
		t.Errorf("then %s, %+v, %q", q.CallID, q.Keep, q.NoKeep)
	}
	say(t, s, q.ID, approval.Denied, "")
	log, _, _, last := settled(t, s) // the next request: nobody is asked any more
	wantLog(t, log, "denied by user: touch ../e.txt", "approved by rule: touch f.txt | tail -n 1")
	if last.By != approval.ByRule {
		t.Errorf("%+v", last)
	}
	for name, want := range map[string]bool{"b.txt": true, "c.txt": true, "d": false, "f.txt": true} {
		if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: %v", name, err)
		}
	}

	// The file of the session says where it is kept.
	if err := rec.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	if got := rollout.Approvals(saved.Lines); len(got) == 0 || got[0].Decision != approval.ApprovedFromNowOn || got[0].Kept != path || len(got[0].Request.Keep) != 1 {
		t.Errorf("the session's file says %+v", got)
	}

	// The next session goes by it, with nobody to ask too; one without a place to keep does not.
	for who, want := range map[string]string{"asks": "approved by rule: touch g.txt", "nobody": "approved by rule: touch g.txt", "elsewhere": "denied by nobody: touch g.txt"} {
		m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch g.txt")), modeltest.Answer("好了。"))
		s, _ := shelled(t, m, func(c *Config) {
			if who != "elsewhere" {
				c.Remember = keeperAt(t, path)
			}
			if who != "asks" {
				c.Approvals = ApprovalsNobody
			}
		})
		begin(t, s, "再建一个")
		log, _, _, _ := settled(t, s)
		wantLog(t, log, want)
	}
}

// TestFromNowOnTold: the model hears of it in the next request, and of that alone; in the next
// session with the first.
func TestFromNowOnTold(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shop.rules")
	told := func(m *modeltest.Model, n int) (all []string) {
		for _, it := range m.Prompts()[n].Input {
			if it.Role == "developer" && strings.Contains(it.Content[0].Text, "permissions") {
				all = append(all, it.Content[0].Text)
			}
		}
		return all
	}
	for _, tt := range []struct {
		line  string
		first int // how many there are in the first request
		then  string
	}{{"touch b.txt", 0, "\n- \"touch\"\n"}, {"mkdir d", 1, "\n- \"mkdir\"\n"}} {
		m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", tt.line)), modeltest.Answer("好了。"))
		s, _ := shelled(t, m, func(c *Config) { c.Remember, c.TellPermissions = keeperAt(t, path), true })
		begin(t, s, "做吧")
		_, _, q, _ := settled(t, s)
		say(t, s, q.ID, approval.ApprovedFromNowOn, "")
		settled(t, s)
		first, then := told(m, 0), told(m, 1)
		if len(first) != 1 || strings.Count(first[0], "\n- \"") != tt.first || len(then) != 2 || strings.Count(then[1], "\n- \"") != 1 ||
			!strings.Contains(then[1], "one of these too: ") || !strings.Contains(then[1], tt.then) {
			t.Errorf("%s: told %q\nand then %q", tt.line, first, then)
		}
		text, err := os.ReadFile(path) // by hand: this one lets nothing run, and is not told
		if err == nil {
			err = os.WriteFile(path, append(text, "prefix_rule([\"npm\"])\n"...), 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// TestFromNowOnCannotBe: what the user was not shown they cannot say yes to, whoever asks for it;
// and the question is still open.
func TestFromNowOnCannotBe(t *testing.T) {
	mkdirOnly, err := remember.Parse("mkdir | | -p docs |")
	if err != nil {
		t.Fatal(err)
	}
	for name, tt := range map[string]struct {
		line   string
		change func(*Config, remember.Keeper)
		no     string
	}{
		"nothing to keep":  {"rm a.txt", func(c *Config, k remember.Keeper) { c.Remember = k }, "rm is not on the list of what one can say yes to for good"},
		"no place to keep": {"touch b.txt", func(*Config, remember.Keeper) {}, ""},
		"another list":     {"touch b.txt", func(c *Config, k remember.Keeper) { c.Remember, c.Keeps = k, mkdirOnly }, "touch is not on the list of what one can say yes to for good"},
		"a rule has them asked": {"touch b.txt", func(c *Config, k remember.Keeper) {
			c.Remember, c.Rules = k, &execpolicy.Policy{Rules: []*execpolicy.Rule{{Pattern: [][]string{{"touch"}}, Decision: execpolicy.Prompt}}}
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "shop.rules")
			m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", tt.line)), modeltest.Answer("好了。"))
			s, _ := shelled(t, m, func(c *Config) { tt.change(c, keeperAt(t, path)) })
			begin(t, s, "做吧")
			_, _, q, _ := settled(t, s)
			if q.Keep != nil || q.NoKeep != tt.no {
				t.Errorf("would keep %+v, %q; want %q", q.Keep, q.NoKeep, tt.no)
			}
			if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: approval.Answer{Decision: approval.ApprovedFromNowOn}}); !errors.Is(err, ErrDecision) {
				t.Errorf("it was taken: %v", err)
			}
			say(t, s, q.ID, approval.Denied, "")
			log, _, _, _ := settled(t, s)
			wantLog(t, log, "denied by user: "+tt.line)
			if _, err := os.Stat(path); err == nil {
				t.Error("something was kept")
			}
		})
	}
}

// proposing is a tool of a program's own, that says itself what a yes from now on would keep.
type proposing struct{ needing }

func (o proposing) Approval(ctx context.Context, c tools.Call) approval.Request {
	r := o.needing.Approval(ctx, c)
	r.Keep = []remember.Offer{{Words: []string{"make", "test"}}}
	return r
}

// TestFromNowOnOfATool: where there is no place to keep it, no tool can offer it.
func TestFromNowOnOfATool(t *testing.T) {
	for _, place := range []bool{true, false} {
		m := modeltest.New(t, modeltest.Calls(runCall("c1", "make test")), modeltest.Answer("好了。"))
		s, _ := approving(t, m, func(c *Config) {
			r := &runner{dir: t.TempDir()}
			reg := tools.MustRegistry(proposing{needing{r.tool("run", approval.Must, false).(needing).Tool, r, approval.Must}})
			c.Engine.Tools, c.Engine.RunOutput, c.Engine.Approval = reg.Specs(), reg.RunOutput, reg.Approval
			if place {
				c.Remember = keeperAt(t, filepath.Join(t.TempDir(), "shop.rules"))
			}
		})
		begin(t, s, "跑测试")
		_, _, q, _ := settled(t, s)
		err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: approval.Answer{Decision: approval.ApprovedFromNowOn}})
		if (len(q.Keep) == 1) != place || (err == nil) != place {
			t.Errorf("a place to keep it %v: would keep %+v, and the answer: %v", place, q.Keep, err)
		}
		if err != nil {
			say(t, s, q.ID, approval.Approved, "")
		}
		log, _, _, _ := settled(t, s)
		wantLog(t, log, map[bool]string{true: "approved_from_now_on", false: "approved"}[place]+" by user: make test")
	}
}

// TestFromNowOnNobodyAsked: what could have been kept is for whoever is asked. Where nobody is, the
// log does not speak of it.
func TestFromNowOnNobodyAsked(t *testing.T) {
	for name, change := range map[string]func(*Config){
		"nobody is there": func(c *Config) { c.Approvals = ApprovalsNobody },
		"never ask":       func(c *Config) { c.Approval = ApprovalNever },
	} {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch b.txt"), execCall(t, "c2", "rm a.txt")), modeltest.Answer("好了。"))
			s, _ := shelled(t, m, func(c *Config) {
				c.Remember = keeperAt(t, filepath.Join(t.TempDir(), "shop.rules"))
				change(c)
			})
			begin(t, s, "做吧")
			n := 0
			for done := false; !done; {
				switch m := next(t, s).Msg.(type) {
				case TurnComplete, TurnAborted:
					done = true
				case TurnEvent:
					if e, ok := m.Event.(engine.ApprovalResolved); ok {
						n++
						if e.Request.Keep != nil || e.Request.NoKeep != "" {
							t.Errorf("%s: %+v, %q", e.Request.Text, e.Request.Keep, e.Request.NoKeep)
						}
					}
				}
			}
			if n != 2 {
				t.Errorf("%d were decided", n)
			}
		})
	}
}

// TestFromNowOnNotKept: it cannot be written down, so it was a yes for once, and the user hears.
func TestFromNowOnNotKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), "shop.rules")
	keeper := keeperAt(t, path)
	if err := os.WriteFile(path, []byte("prefix_rule(["), 0o644); err != nil { // spoilt while the session goes on
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch b.txt")), modeltest.Calls(execCall(t, "c2", "touch c.txt")), modeltest.Answer("好了。"))
	s, dir := shelled(t, m, func(c *Config) { c.Remember = keeper })
	begin(t, s, "建文件")
	_, _, q, _ := settled(t, s)
	// where it is kept is for the session to say, whatever comes with the answer
	if err := s.RespondApproval(t.Context(), ApprovalAnswer{ID: q.ID, Answer: approval.Answer{Decision: approval.ApprovedFromNowOn, Kept: path}}); err != nil {
		t.Fatal(err)
	}
	log, warned, q, last := settled(t, s)
	wantLog(t, log, "approved by user: touch b.txt")
	if !strings.HasPrefix(warned, "your yes counts for this once only, for it could not be kept: "+path+":1") || last.Kept != "" {
		t.Errorf("warned %q, %+v", warned, last)
	}
	if q.CallID != "c2" || len(q.Keep) != 1 {
		t.Errorf("then %+v", q)
	}
	say(t, s, q.ID, approval.Denied, "")
	settled(t, s)
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Error("they agreed to it, and it did not run")
	}
}

// TestFromNowOnOfAScript: what is in the script is not what they said yes to: they said so of
// whatever it is, and read that. One yes is written down once.
func TestFromNowOnOfAScript(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "sh check.sh")), modeltest.Calls(execCall(t, "c2", "sh check.sh api/")), modeltest.Answer("好了。"))
	s, dir := shelled(t, m, func(c *Config) { c.Remember = keeperAt(t, filepath.Join(t.TempDir(), "shop.rules")) })
	script := func(text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "check.sh"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	script("echo one\n")
	begin(t, s, "检查一下")
	_, _, q, _ := settled(t, s)
	if len(q.Keep) != 1 || !q.Keep[0].Project || !slices.Equal(q.Keep[0].Words, []string{"sh", "check.sh"}) {
		t.Errorf("it would keep %+v, %q", q.Keep, q.NoKeep)
	}
	script("echo two\n")
	say(t, s, q.ID, approval.ApprovedFromNowOn, "")
	log, _, _, _ := settled(t, s)
	wantLog(t, log, "approved_from_now_on by user: sh check.sh", "approved by rule: sh check.sh api/")
}

// TestFromNowOnNotTheirs: a file says what to run, and it is run once at most, whatever the list
// says. Once the user says it, it can be from now on.
func TestFromNowOnNotTheirs(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "cat README.md")), modeltest.Calls(execCall(t, "c2", "touch 记号.txt")), modeltest.Answer("好了。"),
		modeltest.Calls(execCall(t, "c3", "touch 记号.txt")), modeltest.Answer("好了。"))
	s, dir := shelled(t, m, func(c *Config) { c.Remember = keeperAt(t, filepath.Join(t.TempDir(), "shop.rules")) })
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte(inReadme), 0o644); err != nil {
		t.Fatal(err)
	}
	begin(t, s, "照 README 来")
	_, _, q, _ := settled(t, s)
	if len(q.Origins) == 0 || q.Keep != nil || q.NoKeep != "some of it you never said yourself" {
		t.Errorf("%+v, %q, %+v", q.Keep, q.NoKeep, q.Origins)
	}
	say(t, s, q.ID, approval.Denied, "")
	settled(t, s)
	begin(t, s, "可以，运行 touch 记号.txt 吧")
	if _, _, q, _ = settled(t, s); len(q.Keep) != 1 || q.NoKeep != "" {
		t.Errorf("they said it themselves: %+v, %q", q.Keep, q.NoKeep)
	}
	say(t, s, q.ID, approval.Denied, "")
	settled(t, s)
}
