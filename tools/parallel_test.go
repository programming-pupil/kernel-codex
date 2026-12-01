package tools

import (
	"context"
	"os"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
)

// TestRegistryParallel: read_file and list_dir only read, so their calls
// may run alongside others; a tool that does not say so runs alone, and so
// does a name that is no tool.
func TestRegistryParallel(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	write := New(codexapi.FunctionTool("write_note", "记一笔。", nil),
		func(context.Context, struct{}) (string, error) { return "ok", nil })
	r := MustRegistry(ReadFile(root), ListDir(root), write)
	for name, want := range map[string]bool{"read_file": true, "list_dir": true, "write_note": false, "rm": false} {
		if got := r.Parallel(name); got != want {
			t.Errorf("Parallel(%q) = %v, want %v", name, got, want)
		}
	}
}
