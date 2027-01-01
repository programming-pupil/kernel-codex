package kcodex_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/fragment"
	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
)

// shell is an exec_command that runs nothing. Each of its commands has to be agreed to.
type shell struct{ ran func(id string) }

func (shell) Spec() codexapi.Tool { return kcodex.ExecCommand().Spec() }

func (shell) command(c tools.Call) string {
	var args struct{ Cmd string }
	_ = json.Unmarshal([]byte(c.Arguments), &args)
	return args.Cmd
}

func (k shell) Approval(_ context.Context, c tools.Call) approval.Request {
	return approval.Request{Need: approval.Must, Kind: approval.Command, Text: k.command(c), Dir: "/work/shop"}
}

func (k shell) Handle(_ context.Context, c tools.Call) (string, error) {
	k.ran(c.ID)
	return "ran", nil
}

// logTool is a tool that anybody may call, and what it returns.
type logTool string

func (logTool) Spec() codexapi.Tool {
	return codexapi.FunctionTool("read_log", "", json.RawMessage(`{"type":"object","properties":{},"additionalProperties":false}`))
}
func (logTool) Approval(context.Context, tools.Call) approval.Request {
	return approval.Request{Need: approval.Free}
}
func (s logTool) Handle(context.Context, tools.Call) (string, error) { return string(s), nil }

// toldRuns are the bodies of what kcodex has told of what runs, in the last request.
func toldRuns(m *modeltest.Model) []string {
	ps := m.Prompts()
	return slices.Collect(fragment.Said(ps[len(ps)-1].Input, fragment.Permissions))
}

// TestPermissionsMatter: what would not run is told of where the model has it; a program
// whose tools need nobody has its model hear nothing of it, until somebody is asked.
func TestPermissionsMatter(t *testing.T) {
	yes := func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
		return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
	}
	sh, allAsked := shell{func(string) {}}, map[string]bool{"read_only_commands": false}
	const instead = "put in your answer, word for word,"
	for name, tt := range map[string]struct {
		cfg  kcodex.Config
		want string
	}{
		"a shell, and nobody there":             {kcodex.Config{Tools: []kcodex.Tool{sh}}, "Nobody is here"},
		"patches, and nobody there":             {kcodex.Config{Tools: []kcodex.Tool{kcodex.ApplyPatch()}}, "Nobody is here"},
		"a shell, asked about":                  {kcodex.Config{Tools: []kcodex.Tool{sh}, Approve: yes}, "says yes or no"},
		"a shell, and the policy is never":      {kcodex.Config{Tools: []kcodex.Tool{sh}, Approve: yes, Approval: kcodex.ApprovalNever}, "policy is never"},
		"nobody there, and the policy is never": {kcodex.Config{Tools: []kcodex.Tool{sh}, Approval: kcodex.ApprovalNever}, "policy is never"},
		"nothing that changes anything":         {kcodex.Config{Tools: []kcodex.Tool{logTool("")}}, ""},
		"the same, and somebody is asked":       {kcodex.Config{Tools: []kcodex.Tool{logTool("")}, Approve: yes}, "says yes or no"},
		"every call runs":                       {kcodex.Config{Tools: []kcodex.Tool{sh}, BypassApprovals: true}, ""},
		"it is not to be told":                  {kcodex.Config{Tools: []kcodex.Tool{sh}, Approve: yes, NoPermissionsInstructions: true}, ""},
		"no command is known to only look":      {kcodex.Config{Tools: []kcodex.Tool{sh}, Approve: yes, Features: allAsked}, "says yes or no.\n"},
		"the same, and nobody there":            {kcodex.Config{Tools: []kcodex.Tool{sh}, Features: allAsked}, "no patch. Do not look"},
	} {
		t.Run(name, func(t *testing.T) {
			m := modeltest.New(t, modeltest.Answer("在。"))
			tt.cfg.Model, tt.cfg.ModelName = m, "fake"
			a, err := kcodex.New(tt.cfg)
			if err != nil {
				t.Fatal(err)
			}
			s := a.Start(t.Context())
			t.Cleanup(func() { _ = s.Close() })
			if _, err := s.Run(t.Context(), "在吗", nil); err != nil {
				t.Fatal(err)
			}
			got := strings.Join(toldRuns(m), "|")
			if !strings.Contains(got, tt.want) || (got == "") != (tt.want == "") || strings.Contains(got, instead) != strings.HasPrefix(got, "\nNobody") {
				t.Errorf("told %q", got)
			}
		})
	}
}

// TestPermissionsPlace: behind the rules of the project, which may say to run something, and
// before how things are. What the company adds stays last.
func TestPermissionsPlace(t *testing.T) {
	m := &noting{Model: modeltest.New(t, modeltest.Answer("在。"))}
	cfg := allSorts(m, twoProjects(t), filepath.Join(t.TempDir(), "sessions"))
	cfg.Tools = []kcodex.Tool{shell{func(string) {}}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	say(t, opened(t)(a.StartWith(t.Context(), kcodex.StartOptions{})), "在吗")
	kinds, _ := besides(t, m.last(t))
	if want := []string{"additional_tools", "developer_instructions", "agents_md", "permissions instructions", "environment_context", "managed_developer_instructions"}; !slices.Equal(kinds, want) {
		t.Errorf("%q, want %q", kinds, want)
	}
}

// TestPermissionsLess: a model that has nothing to run with is told nothing, but not if it was
// told before that the user is asked: that is not so any more.
func TestPermissionsLess(t *testing.T) {
	m := modeltest.New(t, modeltest.Answer("在。"), modeltest.Answer("在。"))
	cfg := kcodex.Config{Model: m, ModelName: "fake", SessionsDir: t.TempDir(), Tools: []kcodex.Tool{shell{func(string) {}}},
		Approve: func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
			return kcodex.ApprovalAnswer{}, nil
		}}
	a, err := kcodex.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := a.Start(t.Context())
	say(t, s, "在吗")
	_ = s.Close()
	cfg.Tools, cfg.Approve = []kcodex.Tool{logTool("")}, nil
	if a, err = kcodex.New(cfg); err != nil {
		t.Fatal(err)
	}
	say(t, opened(t)(a.ResumeID(t.Context(), s.ID())), "还在吗")
	if got := toldRuns(m); len(got) != 2 || !strings.Contains(got[1], "Nobody is here") {
		t.Errorf("told %q", got)
	}
}
