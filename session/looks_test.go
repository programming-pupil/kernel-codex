package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/model"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/readonly"
	"github.com/programming-pupil/kernel-codex/rollout"
	"github.com/programming-pupil/kernel-codex/shellenv"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/usershell"
	"github.com/programming-pupil/kernel-codex/usershell/shelltest"
)

// Lesson 111: a command that only looks runs, whoever is or is not there to be asked.

// shelled is a session of m that has exec_command, in a directory with a.txt in it, and
// whose commands read no startup files.
func shelled(t *testing.T, m model.Model, change ...func(*Config)) (*Session, string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := config(m)
	reg := tools.MustRegistry(tools.ExecCommand())
	cfg.Engine.Tools, cfg.Engine.RunTool, cfg.Engine.RunOutput = reg.Specs(), nil, reg.RunOutput
	cfg.Engine.Parallel, cfg.Engine.FinishesOnCancel, cfg.Engine.Approval = reg.Parallel, reg.FinishesOnCancel, reg.Approval
	cfg.Cwd, cfg.Approvals, cfg.ReadOnly = dir, ApprovalsAsk, readonly.Known
	cfg.Shell, cfg.NoLoginShell = shelltest.Need(t, usershell.Bash), true
	cfg.CommandEnv = shellenv.Env{Base: shelltest.Env(t, shelltest.Home(t, nil))}
	for _, f := range change {
		f(&cfg)
	}
	s := Start(t.Context(), cfg)
	t.Cleanup(func() { _ = s.ShutdownAndWait(t.Context()) })
	return s, dir
}

func execCall(t *testing.T, id, cmd string) codexapi.Item {
	t.Helper()
	b, err := json.Marshal(map[string]string{"cmd": cmd})
	if err != nil {
		t.Fatal(err)
	}
	return modeltest.Call(id, "exec_command", string(b))
}

// TestLooksRun: at each way to answer there is, the line that only looks runs and it is
// written down; the one with something else in it goes as all did before.
func TestLooksRun(t *testing.T) {
	never := func(c *Config) { c.Approval = ApprovalNever }
	for _, tt := range []struct {
		name    string
		change  func(*Config)
		want    []string
		refused []string
		reads   string // of the one that did not run
	}{
		{"asked", nil, []string{"approved by read_only: cat a.txt | head -1", "asked cat a.txt; touch b.txt", "denied by user: cat a.txt; touch b.txt", "complete"}, []string{"c2"}, ""},
		{"never", never, []string{"approved by read_only: cat a.txt | head -1", "denied by policy: cat a.txt; touch b.txt", "complete"}, []string{"c2"},
			"This command needs a person's go-ahead, and the approval policy is never to ask for one, so it did not run. It is needed for \"touch b.txt\" (touch is not known to only look). Nobody said no: it may well be right. A line that only looks still runs."},
		{"nobody", func(c *Config) { c.Approvals = ApprovalsNobody }, []string{"approved by read_only: cat a.txt | head -1", "denied by nobody: cat a.txt; touch b.txt", "complete"}, []string{"c2"},
			"This command needs a person's go-ahead, and nobody is here to give it, so it did not run. It is needed for \"touch b.txt\" (touch is not known to only look)."},
		{"everything runs", func(c *Config) { c.Approvals = ApprovalsOff }, []string{"complete"}, nil, ""},
		{"no list", func(c *Config) { c.ReadOnly = nil }, []string{"asked cat a.txt | head -1", "denied by user: cat a.txt | head -1", "asked cat a.txt; touch b.txt", "denied by user: cat a.txt; touch b.txt", "complete"}, []string{"c1", "c2"}, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "cat a.txt | head -1"), execCall(t, "c2", "cat a.txt; touch b.txt")), modeltest.Answer("好了。"))
			s, dir := shelled(t, m, func(c *Config) {
				if tt.change != nil {
					tt.change(c)
				}
			})
			begin(t, s, "看看")
			var log, refused []string // that one did not run may be told before the next is asked about, or after
			for len(log) == 0 || log[len(log)-1] != "complete" {
				l := approvalLog(next(t, s))
				if l == "" || strings.HasPrefix(l, "start") || strings.HasPrefix(l, "done") {
					continue
				}
				if call, ok := strings.CutPrefix(l, "refused "); ok {
					refused = append(refused, call)
					continue
				}
				if log = append(log, l); strings.HasPrefix(l, "asked") {
					say(t, s, openOne(s), approval.Denied, "")
				}
			}
			wantLog(t, log, tt.want...)
			if !slices.Equal(refused, tt.refused) {
				t.Errorf("did not run: %q", refused)
			}
			if _, err := os.Stat(filepath.Join(dir, "b.txt")); (err == nil) != (tt.name == "everything runs") {
				t.Errorf("b.txt: %v", err)
			}
			if got := outputOf(m.Prompts()[1], "c1"); tt.name != "no list" && !strings.HasSuffix(got, "Output:\nhello\n") {
				t.Errorf("the model reads %q", got)
			}
			if got := outputOf(m.Prompts()[1], "c2"); tt.reads != "" && !strings.HasPrefix(got, tt.reads) {
				t.Errorf("the model reads %q", got)
			}
		})
	}
}

// TestLooksWrittenDown: the session's file has what ran without a question, and of a line
// that was asked about which of its commands it was.
func TestLooksWrittenDown(t *testing.T) {
	m := modeltest.New(t, modeltest.Calls(execCall(t, "c1", "cat a.txt"), execCall(t, "c2", "cat a.txt; touch b.txt")), modeltest.Answer("好了。"))
	rec := newRollout(t, t.TempDir(), nil)
	s, _ := shelled(t, m, func(c *Config) { c.Rollout = rec })
	begin(t, s, "看看")
	_, q := askedOf(t, s)
	say(t, s, q.ID, approval.Approved, "")
	restOf(t, s)
	if err := rec.Flush(); err != nil {
		t.Fatal(err)
	}
	saved, err := rollout.Load(rec.Path())
	if err != nil {
		t.Fatal(err)
	}
	got := rollout.Approvals(saved.Lines)
	if len(got) != 2 || got[0].By != approval.ByReadOnly || got[0].Request.Text != "cat a.txt" || got[0].Request.Parts != nil || !got[0].Asked.IsZero() {
		t.Fatalf("%+v", got)
	}
	want := []readonly.Part{{Text: "cat a.txt"}, {Text: "touch b.txt", Why: "touch is not known to only look"}}
	if got[1].By != approval.ByUser || !reflect.DeepEqual(got[1].Request.Parts, want) {
		t.Errorf("%+v", got[1])
	}
}
