package tools_test

import (
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools"
)

func TestListDir(t *testing.T) {
	root := openRoot(t)
	if err := root.Mkdir("empty", 0o755); err != nil {
		t.Fatal(err)
	}
	r := tools.MustRegistry(tools.ListDir(root))
	tests := []struct {
		name, args, want string
	}{
		{"the root", `{"path":"."}`, "README.md\ncmd/\nempty/\ngo.mod\n"},
		{"below the root", `{"path":"cmd"}`, "main.go\n"},
		{"written another way", `{"path":"./cmd/"}`, "main.go\n"},
		{"empty", `{"path":"empty"}`, "(empty directory)"},
		{"missing", `{"path":"docs"}`, "error: openat docs: no such file or directory"},
		{"leaves the root", `{"path":".."}`, "error: openat ..: path escapes from parent"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := run(r, "list_dir", tt.args); got != tt.want {
				t.Errorf("list_dir %s = %q, want %q", tt.args, got, tt.want)
			}
		})
	}
	// A file is not a directory. The error names it by its full path:
	// check only how it ends.
	if got := run(r, "list_dir", `{"path":"go.mod"}`); !strings.HasPrefix(got, "error: ") || !strings.HasSuffix(got, "not a directory") {
		t.Errorf("list_dir of a file = %q", got)
	}
}
