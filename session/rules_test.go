package session

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/execpolicy"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 115: what a rule is about is settled before anybody is asked, and where nobody ever
// is (-yolo) too.

const fileRules = `
prefix_rule(["touch", "ok.txt"])
prefix_rule(["touch", "no.txt"], "forbidden", justification = "the shop has one already")
prefix_rule(["touch", "ask.txt"], "prompt")
`

func TestRulesAtTheGate(t *testing.T) {
	rules, err := execpolicy.Read("shop.rules", fileRules)
	if err != nil {
		t.Fatal(err)
	}
	const no, outcome = "denied by rule: touch no.txt", `A rule forbids "touch no.txt", whoever asks for it. This command did not run. The rule's reason: the shop has one already`
	never := func(c *Config) { c.Approval = ApprovalNever }
	for _, tt := range []struct {
		name   string
		change func(*Config)
		want   []string // of ok.txt, no.txt, ask.txt, $w.txt and free.txt
		files  string
		reads  string // of ask.txt
	}{
		{"asked", nil, []string{"approved by rule: touch ok.txt", no, "asked touch ask.txt", "approved by user: touch ask.txt", "asked touch $w.txt", "approved by user: touch $w.txt", "asked touch free.txt", "approved by user: touch free.txt"},
			"ask.txt free.txt ok.txt", ""},
		{"never", never, []string{"approved by rule: touch ok.txt", no, "denied by policy: touch ask.txt", "denied by policy: touch $w.txt", "denied by policy: touch free.txt"},
			"ok.txt", `This command needs a person's go-ahead, and the approval policy is never to ask for one, so it did not run. It is needed for "touch ask.txt" (a rule has a person asked each time). Nobody said no`},
		{"nobody", func(c *Config) { c.Approvals = ApprovalsNobody }, []string{"approved by rule: touch ok.txt", no, "denied by nobody: touch ask.txt", "denied by nobody: touch $w.txt", "denied by nobody: touch free.txt"},
			"ok.txt", `This command needs a person's go-ahead, and nobody is here to give it, so it did not run. It is needed for "touch ask.txt"`},
		{"everything runs", func(c *Config) { c.Approvals = ApprovalsOff }, []string{no, "denied by policy: touch ask.txt", "denied by policy: touch $w.txt"}, "free.txt ok.txt", "This command needs a person's go-ahead, and the approval policy is never to ask for one"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch ok.txt"), execCall(t, "c2", "touch no.txt"), execCall(t, "c3", "touch ask.txt"),
				execCall(t, "c4", "touch $w.txt"), execCall(t, "c5", "touch free.txt")), modeltest.Answer("好了。"))
			s, dir := shelled(t, m, func(c *Config) {
				c.Rules, c.TellPermissions = rules, true
				if tt.change != nil {
					tt.change(c)
				}
			})
			begin(t, s, "建文件")
			var log []string
			for len(log) == 0 || log[len(log)-1] != "complete" {
				l := approvalLog(next(t, s))
				if l == "" || strings.HasPrefix(l, "start") || strings.HasPrefix(l, "done") || strings.HasPrefix(l, "refused") {
					continue
				}
				if log = append(log, l); strings.HasPrefix(l, "asked") {
					say(t, s, openOne(s), approval.Approved, "")
				}
			}
			log, want := slices.Sorted(slices.Values(log)), slices.Sorted(slices.Values(append(slices.Clone(tt.want), "complete"))) // the calls run side by side
			wantLog(t, log, want...)
			at, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
			for i := range at {
				at[i] = filepath.Base(at[i])
			}
			if got := strings.TrimPrefix(strings.Join(at, " "), ".txt "); got != "a.txt "+tt.files { // .txt: $w is nothing
				t.Errorf("there is %s", got)
			}
			told := ""
			for _, it := range m.Prompts()[0].Input {
				if it.Role == "developer" {
					told += it.Content[0].Text
				}
			}
			for _, says := range []string{`nobody asked, runs "touch ok.txt".`, `is "touch no.txt" (the shop has one already). Do not`, `each time about "touch ask.txt"`} {
				if got := strings.Contains(told, says); got != (tt.name != "everything runs" || !strings.Contains(says, "ok.txt")) { // what runs anyway, it need not be told
					t.Errorf("the model is told %q: %v\n%s", says, got, told)
				}
			}
			p := m.Prompts()[1]
			if got := outputOf(p, "c2"); !strings.HasPrefix(got, outcome) {
				t.Errorf("of what is forbidden the model reads %q", got)
			}
			if got := outputOf(p, "c3"); tt.reads != "" && !strings.HasPrefix(got, tt.reads) {
				t.Errorf("of what is to be asked about the model reads %q", got)
			}
			if got := outputOf(p, "c4"); tt.reads != "" && !strings.Contains(got, `may be "touch no.txt", which a rule forbids (the shop has one already): part of it is known only once it runs`) {
				t.Errorf("of what may be forbidden the model reads %q", got)
			}
		})
	}
}

// TestRulesOffAlone: rules that only allow change nothing where every call runs anyway: nobody
// looks at the calls.
func TestRulesOffAlone(t *testing.T) {
	rules, err := execpolicy.Read("shop.rules", `prefix_rule(["touch", "ok.txt"])`)
	if err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch b.txt")), modeltest.Answer("好了。"))
	s, dir := shelled(t, m, func(c *Config) { c.Rules, c.Approvals = rules, ApprovalsOff })
	begin(t, s, "建文件")
	restOf(t, s)
	if _, err := os.Stat(filepath.Join(dir, "b.txt")); err != nil {
		t.Error(err)
	}
}

// TestRulesWithoutAShell: a model that has no commands to run is not told of rules for them.
func TestRulesWithoutAShell(t *testing.T) {
	rules, err := execpolicy.Read("shop.rules", fileRules)
	if err != nil {
		t.Fatal(err)
	}
	for _, has := range []tools.Tool{tools.ExecCommand(), tools.ApplyPatch()} {
		m := modeltest.New(t, modeltest.Answer("好。"))
		s, _ := shelled(t, m, func(c *Config) {
			c.Engine.Tools, c.Rules, c.TellPermissions = tools.MustRegistry(has).Specs(), rules, true
		})
		begin(t, s, "你好")
		restOf(t, s)
		told := ""
		for _, it := range m.Prompts()[0].Input {
			if it.Role == "developer" {
				told += it.Content[0].Text
			}
		}
		if got := strings.Contains(told, "touch ok.txt"); got != (has.Spec().Name == "exec_command") || told == "" {
			t.Errorf("with %s and no other tool: %v\n%s", has.Spec().Name, got, told)
		}
	}
}

// TestRulesWrittenDown: the session's file has which rule it was, and where that stands.
func TestRulesWrittenDown(t *testing.T) {
	rules, err := execpolicy.Read("shop.rules", fileRules)
	if err != nil {
		t.Fatal(err)
	}
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "touch ok.txt"), execCall(t, "c2", "touch no.txt")), modeltest.Answer("好了。"))
	rec := newRollout(t, t.TempDir(), nil)
	s, _ := shelled(t, m, func(c *Config) { c.Rollout, c.Rules = rec, rules })
	begin(t, s, "建文件")
	restOf(t, s)
	if err := rec.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	got := rollout.Approvals(saved.Lines)
	if len(got) != 2 {
		t.Fatalf("%+v", got)
	}
	for i, at := range []string{"shop.rules:2", "shop.rules:3"} {
		if a := got[i]; a.By != approval.ByRule || a.Decision.Allows() != (i == 0) || len(a.Request.Rules) != 1 || a.Request.Rules[0].At != at {
			t.Errorf("%+v", a)
		}
	}
}
