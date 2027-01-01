package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/approval"
	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/engine"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/whereis"
)

// shop are permissions with lines below :workspace_roots; what else there is may be read.
func shop(t *testing.T, lines map[string]any) *door.Permissions {
	t.Helper()
	files, _, err := access.ReadFiles(map[string]any{access.Root: "read", access.Workspace: lines})
	if err != nil {
		t.Fatal(err)
	}
	return &door.Permissions{Profile: access.Profile{Name: "shop", Files: files}}
}

// TestPermissionsHold: a session's tools, and its AGENTS.md, go by its permissions, where the session works now;
// without any, all is as it was.
func TestPermissionsHold(t *testing.T) {
	for _, held := range []bool{false, true} {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for name, text := range map[string]string{"keys/k.txt": "fake\n", "a.txt": "hello\n", ".git/HEAD": ""} {
			if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Symlink("keys/k.txt", filepath.Join(dir, "AGENTS.md")); err != nil {
			t.Skip("no symlinks here:", err)
		}
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		m := modeltest.New(t, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"keys/k.txt"}`), modeltest.Call("c2", "read_file", `{"path":"a.txt"}`),
			modeltest.Call("c3", "list_dir", `{"path":"keys"}`)), modeltest.Answer("好了。"))
		s, _ := shelled(t, m, func(c *Config) {
			reg := tools.MustRegistry(tools.ReadFile(root), tools.ListDir(root))
			c.Engine.Tools, c.Engine.RunOutput, c.Engine.Parallel, c.Engine.Approval = reg.Specs(), reg.RunOutput, reg.Parallel, reg.Approval
			c.Cwd, c.AgentsMD = dir, &agentsmd.Config{}
			if held {
				c.Permissions = shop(t, map[string]any{".": "write", "keys": "deny"})
			}
		})
		begin(t, s, "看看 keys")
		_, warned, _, _ := settled(t, s)
		reqs := m.Prompts()
		if len(reqs) != 2 {
			t.Fatalf("%d requests", len(reqs))
		}
		got := outputs(m)
		first, err := json.Marshal(reqs[0].Input)
		if err != nil {
			t.Fatal(err)
		}
		told := strings.Contains(string(first), "fake")
		if got["c2"] != "hello\n" {
			t.Errorf("held %v: %q", held, got)
		}
		shut := func(s string) bool { return strings.Contains(s, `the permissions have ":workspace_roots/keys = deny"`) }
		if shut(got["c1"]) != held || shut(got["c3"]) != held || shut(warned) != held || told == held || strings.Contains(got["c1"], "fake") == held {
			t.Errorf("held %v: %q; warned %q; told of the keys: %v", held, got, warned, told)
		}
	}
}

// TestNoDoorNoTurn: permissions that cannot be put on this machine are an error of the turn, and not of none.
func TestNoDoorNoTurn(t *testing.T) {
	m := modeltest.New(t) // it is not asked
	s, _ := shelled(t, m, func(c *Config) {
		c.Permissions = &door.Permissions{Profile: access.Profile{Files: []access.Line{{At: "x", Mode: access.Deny}}}}
	})
	begin(t, s, "看看")
	settled(t, s)
	if n := len(m.Prompts()); n != 0 {
		t.Errorf("%d requests went out", n)
	}
}

// TestPatchBeyond: a patch that writes where the permissions do not let it is asked about, with why, and a yes is
// to that; where nobody is asked about anything it does not run, and what it may write it writes; and nobody is asked
// about one that writes where nothing is to be written, whoever agrees.
func TestPatchBeyond(t *testing.T) {
	add := func(path string) codexapi.Item {
		b, err := json.Marshal(map[string]string{"input": "*** Begin Patch\n*** Add File: " + path + "\n+x\n*** End Patch"})
		if err != nil {
			t.Fatal(err)
		}
		return modeltest.Call(strings.ReplaceAll(path, "/", "-"), "apply_patch", string(b))
	}
	for _, tt := range []struct {
		name      string
		approvals Approvals
		approval  string
		want      string   // who decided what, in order
		files     []string // that are there then
		reads     string   // of docs/a.md, if it was not written
	}{
		{"somebody is asked", ApprovalsAsk, "", "a.txt: approved by user; docs/a.md: approved by user, beyond; docs/a.md: approved by session, beyond; .git/hooks/x: denied by user, beyond, once", []string{"a.txt", "docs/a.md"}, ""},
		{"nobody is there", ApprovalsNobody, "", "a.txt: denied by nobody; docs/a.md: denied by nobody, beyond; docs/a.md: denied by nobody, beyond; .git/hooks/x: denied by nobody, beyond, once", nil,
			`This patch needs a person's go-ahead, and nobody is here to give it, so it did not run. DIR/docs/a.md is not to be written: the permissions have ":workspace_roots/docs = read". Nobody said no`},
		{"the policy is never", ApprovalsAsk, ApprovalNever, "a.txt: denied by policy; docs/a.md: denied by policy, beyond; docs/a.md: denied by policy, beyond; .git/hooks/x: denied by policy, beyond, once", nil, "This patch needs a person's go-ahead, and the approval policy is never to ask for one, so it did not run. DIR/docs/a.md is not to be written"},
		{"nobody is asked about anything", ApprovalsOff, "", "docs/a.md: denied by permissions, beyond; docs/a.md: denied by permissions, beyond; .git/hooks/x: denied by permissions, beyond, once", []string{"a.txt"},
			`This patch did not run. DIR/docs/a.md is not to be written: the permissions have ":workspace_roots/docs = read". Nobody is asked about anything here.`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			calls := []codexapi.Item{add("a.txt"), add("docs/a.md"), add("keys/new"), add("docs/a.md"), add(".git/hooks/x")}
			calls[3].CallID = "again"
			m := modeltest.New(t, modeltest.Calls(calls...), modeltest.Answer("好了。"))
			s, dir := shelled(t, m, func(c *Config) {
				reg := tools.MustRegistry(tools.ApplyPatch())
				c.Engine.Tools, c.Engine.RunOutput, c.Engine.Parallel, c.Engine.Approval = reg.Specs(), reg.RunOutput, reg.Parallel, reg.Approval
				c.Permissions, c.Approvals, c.Approval = shop(t, map[string]any{".": "write", "docs": "read", "keys": "deny"}), tt.approvals, tt.approval
				if err := os.Remove(filepath.Join(c.Cwd, "a.txt")); err != nil {
					t.Fatal(err)
				}
			})
			begin(t, s, "写几个文件")
			var log []string
			for done := false; !done; {
				ev := next(t, s)
				switch m := ev.Msg.(type) {
				case ApprovalRequested:
					d := approval.Approved
					if len(m.Beyond) > 0 {
						d = approval.ApprovedForSession
					}
					if m.Once {
						d = approval.Denied
					}
					say(t, s, m.ID, d, "")
				case TurnComplete, TurnAborted:
					done = true
				case TurnEvent:
					if e, ok := m.Event.(engine.ApprovalResolved); ok {
						rel, err := filepath.Rel(whereis.Real(dir), e.Request.Paths[0])
						if err != nil {
							t.Fatal(err)
						}
						line := rel + ": " + strings.TrimSuffix(string(e.Decision), "_for_session") + " by " + string(e.By)
						if len(e.Request.Beyond) > 0 {
							line += ", beyond"
						}
						if e.Request.Once {
							line += ", once"
						}
						log = append(log, line)
					}
				}
			}
			if got := strings.Join(log, "; "); got != tt.want {
				t.Errorf("decided:\n%s\nwant:\n%s", got, tt.want)
			}
			for _, name := range []string{"a.txt", "docs/a.md", "keys/new", ".git/hooks/x"} {
				if _, err := os.Stat(filepath.Join(dir, name)); (err == nil) != slices.Contains(tt.files, name) {
					t.Errorf("%s: %v", name, err)
				}
			}
			out := outputs(m)
			if got := strings.ReplaceAll(out["docs-a.md"], whereis.Real(dir), "DIR"); tt.reads != "" && !strings.HasPrefix(got, tt.reads) {
				t.Errorf("the model reads %q", got)
			}
			if got := out["keys-new"]; !strings.Contains(got, `the permissions have ":workspace_roots/keys = deny". Nobody can be asked`) {
				t.Errorf("of what is shut it reads %q", got)
			}
		})
	}
}
