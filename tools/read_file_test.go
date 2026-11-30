package tools_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// openRoot makes a directory with go.mod and cmd/main.go and opens it as
// the root the tools work below. A file next to the root stands for one
// the tools must not reach.
func openRoot(t *testing.T) *os.Root {
	t.Helper()
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	for name, data := range map[string]string{
		"go.mod":      "module example\n\ngo 1.25\n",
		"cmd/main.go": "package main\n",
		"README.md":   "# example\n",
		"../secret":   "the key\n",
	} {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func run(r *tools.Registry, name, args string) string {
	return r.Run(context.Background(), codexapi.Item{Type: "function_call", CallID: "call_1", Name: name, Arguments: args})
}

func TestReadFile(t *testing.T) {
	r := tools.MustRegistry(tools.ReadFile(openRoot(t)))
	tests := []struct {
		name, args, want string
	}{
		{"reads a file", `{"path":"go.mod"}`, "module example\n\ngo 1.25\n"},
		{"below the root", `{"path":"cmd/main.go"}`, "package main\n"},
		{"missing file", `{"path":"Makefile"}`, "error: openat Makefile: no such file or directory"},
		{"leaves the root", `{"path":"../secret"}`, "error: openat ../secret: path escapes from parent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(r, "read_file", tt.args); got != tt.want {
				t.Errorf("read_file %s = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
	// The error names the directory by its full path, which differs from
	// machine to machine: check only how it starts and ends.
	if got := run(r, "read_file", `{"path":"cmd"}`); !strings.HasPrefix(got, "error: read ") || !strings.HasSuffix(got, "is a directory") {
		t.Errorf("read_file of a directory = %q", got)
	}
	if spec := tools.ReadFile(nil).Spec(); spec.Name != "read_file" || !strings.Contains(string(spec.Parameters), `"path"`) {
		t.Errorf("ReadFile(nil).Spec() = %+v", spec)
	}
}
