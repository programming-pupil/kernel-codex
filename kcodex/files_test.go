package kcodex_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/kcodex"
	"github.com/programming-pupil/kernel-codex/kcodex/kcodextest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestFilesHeld: Config.Permissions hold for the tools of a session, whoever says yes, and where every call runs; what
// the program does to its table afterwards is its own affair; and without any all is as it was.
func TestFilesHeld(t *testing.T) {
	patch := func(id, path string) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(id, "apply_patch", `{"input":"*** Begin Patch\n*** Add File: `+path+`\n+x\n*** End Patch"}`))
	}
	for _, tt := range []struct {
		name         string
		held, bypass bool
		read         string // of keys/k.txt
		files        string // that are written
		asked        int
	}{
		{"none", false, false, "fake\n", "a.txt docs/a.txt keys/new.txt", 3},
		{"none, and every call runs", false, true, "fake\n", "a.txt docs/a.txt keys/new.txt", 0},
		{"held", true, false, "error: ", "a.txt docs/a.txt", 2},
		{"held, and every call runs", true, true, "error: ", "a.txt docs/a.txt", 0}, // Lesson 119: docs is for who says yes, and they all did
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, d := range []string{"keys", "docs"} {
				if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "keys", "k.txt"), []byte("fake\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			asked := 0
			cfg := kcodex.Config{Cwd: dir, Tools: []kcodex.Tool{kcodex.ReadFile(root), kcodex.ApplyPatch()}, BypassApprovals: tt.bypass,
				Approve: func(context.Context, kcodex.ApprovalRequest) (kcodex.ApprovalAnswer, error) {
					asked++
					return kcodex.ApprovalAnswer{Decision: kcodex.Approved}, nil
				}}
			if tt.held {
				p := kcodex.Workspace()
				p.Files = append(p.Files, kcodex.Line{At: kcodex.AtWorkspace, Sub: "keys", Mode: kcodex.AccessDeny}, kcodex.Line{At: kcodex.AtWorkspace, Sub: "docs", Mode: kcodex.AccessRead})
				cfg.Permissions = &kcodex.Permissions{Profile: p}
			}
			h := kcodextest.NewWith(t, kcodextest.Options{Config: cfg}, modeltest.Calls(modeltest.Call("c1", "read_file", `{"path":"keys/k.txt"}`)),
				patch("c2", "a.txt"), patch("c3", "docs/a.txt"), patch("c4", "keys/new.txt"), modeltest.Answer("好了。"))
			if tt.held {
				clear(cfg.Permissions.Profile.Files)
			}
			if _, err := h.Session.Run(t.Context(), "看看", nil); err != nil {
				t.Fatal(err)
			}
			if got := output(h, "c1"); !strings.HasPrefix(got, tt.read) {
				t.Errorf("read: %q", got)
			}
			var files []string
			for _, name := range []string{"a.txt", "docs/a.txt", "keys/new.txt"} {
				if _, err := os.Stat(filepath.Join(dir, name)); err == nil {
					files = append(files, name)
				}
			}
			if got := strings.Join(files, " "); got != tt.files || asked != tt.asked {
				t.Errorf("there is %s, asked %d times", got, asked)
			}
		})
	}
	_, err := kcodex.New(kcodex.Config{Model: modeltest.New(t), ModelName: "gpt-test", Permissions: &kcodex.Permissions{Profile: kcodex.Profile{Files: []kcodex.Line{{At: "~/keys", Mode: kcodex.AccessDeny}}}}})
	if err == nil || !strings.Contains(err.Error(), "kcodex: Config.Permissions: ") || !strings.Contains(err.Error(), "nobody said where ~ is") {
		t.Errorf("a line about ~, and nobody says where that is: %v", err)
	}
}
