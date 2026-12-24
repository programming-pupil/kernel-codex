package tools_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/patch"
	"github.com/programming-pupil/kernel-codex/tools"
)

// patchCall is a call of apply_patch with the lines between *** Begin
// Patch and *** End Patch.
func patchCall(lines ...string) codexapi.Item {
	args, _ := json.Marshal(map[string]string{"input": "*** Begin Patch\n" + strings.Join(lines, "\n") + "\n*** End Patch"})
	return codexapi.Item{Type: "function_call", CallID: "call_1", Name: "apply_patch", Arguments: string(args)}
}

// patchTurn is a registry of apply_patch, and a turn in a directory where
// a.txt says "one".
func patchTurn(t *testing.T) (r *tools.Registry, ctx context.Context, file string) {
	t.Helper()
	dir := t.TempDir()
	file = filepath.Join(dir, "a.txt")
	if err := os.WriteFile(file, []byte("one\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	return tools.MustRegistry(tools.ApplyPatch()), tools.WithTurn(t.Context(), tools.Turn{Cwd: dir}), file
}

func TestApplyPatch(t *testing.T) {
	r, ctx, file := patchTurn(t)
	for _, tt := range []struct {
		name string
		call codexapi.Item
		out  string
		ok   bool
		text string // a.txt after it
	}{
		{"it fits", patchCall("*** Update File: a.txt", "@@", "-one", "+two"),
			"Success. Updated the following files:\nM a.txt\n", true, "two\n"},
		{"it does not", patchCall("*** Update File: a.txt", "@@", "-one", "+three"),
			"error: apply_patch verification failed: Failed to find expected lines in a.txt:\none\nNo files were changed", false, "two\n"},
		{"it is no patch", codexapi.Item{Type: "function_call", CallID: "call_1", Name: "apply_patch", Arguments: `{"input":"- one\n+ two"}`},
			"error: apply_patch verification failed: invalid patch: The first line of the patch must be '*** Begin Patch'\nNo files were changed", false, "two\n"},
	} {
		out, ok := r.RunCall(ctx, tt.call)
		if out != tt.out || ok != tt.ok {
			t.Errorf("%s:\n got %q, %v\nwant %q, %v", tt.name, out, ok, tt.out, tt.ok)
		}
		if data, _ := os.ReadFile(file); string(data) != tt.text {
			t.Errorf("%s: a.txt is %q, want %q", tt.name, data, tt.text)
		}
	}
}

// A patch runs alone, and answers for itself when the turn is stopped:
// only it knows whether a file was changed.
func TestApplyPatchStopped(t *testing.T) {
	r, ctx, file := patchTurn(t)
	if r.Parallel("apply_patch") || !r.FinishesOnCancel("apply_patch") {
		t.Errorf("Parallel %v, FinishesOnCancel %v, want false, true", r.Parallel("apply_patch"), r.FinishesOnCancel("apply_patch"))
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	out, _ := r.RunCall(ctx, patchCall("*** Update File: a.txt", "@@", "-one", "+two"))
	if !regexp.MustCompile(`^Wall time: \d+\.\d seconds\naborted by user\nNo files were changed$`).MatchString(out) {
		t.Errorf("answer: %q", out)
	}
	if data, _ := os.ReadFile(file); string(data) != "one\n" {
		t.Errorf("a.txt is %q", data)
	}
}

// The example the model learns the format from must be right.
func TestApplyPatchDescription(t *testing.T) {
	s := tools.ApplyPatch().Spec().Description
	from, to := strings.Index(s, "*** Begin Patch"), strings.Index(s, "*** End Patch")
	p, err := patch.Parse(s[from : to+len("*** End Patch")])
	if err != nil {
		t.Fatal(err)
	}
	if want := "M src/app.py -> src/main.py, A hello.txt, D obsolete.txt"; p.String() != want {
		t.Errorf("the example is %s, want %s", p, want)
	}
}
