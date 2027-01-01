package session

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/access"
	"github.com/programming-pupil/kernel-codex/agentsmd"
	"github.com/programming-pupil/kernel-codex/door"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/tools"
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
