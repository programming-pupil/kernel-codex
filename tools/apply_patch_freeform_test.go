package tools_test

import (
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/tools"
)

// Lesson 56: apply_patch as a custom tool.

// TestApplyPatchFreeform: the same patch in a custom call and in a
// function's arguments does the same.
func TestApplyPatchFreeform(t *testing.T) {
	const cut = "error: apply_patch verification failed: invalid patch: The last line of the patch must be '*** End Patch'\nNo files were changed"
	for _, tt := range []struct {
		name, input, out string
		ok               bool
		text             string // a.txt after it
	}{
		{"it fits", "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two \"2\"\n*** End Patch\n",
			"Success. Updated the following files:\nM a.txt\n", true, "two \"2\"\n"},
		// Half a patch is a patch, all but its last line: that is what the
		// last line is for.
		{"cut off", "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two", cut, false, "one\n"},
	} {
		r, ctx, file := patchTurn(t)
		out, ok := r.RunCall(ctx, codexapi.Item{Type: "custom_tool_call", CallID: "call_1", Name: "apply_patch", Input: tt.input})
		if out != tt.out || ok != tt.ok {
			t.Errorf("%s:\n got %q, %v\nwant %q, %v", tt.name, out, ok, tt.out, tt.ok)
		}
		if data, _ := os.ReadFile(file); string(data) != tt.text {
			t.Errorf("%s: a.txt is %q, want %q", tt.name, data, tt.text)
		}
	}
}

// TestApplyPatchGrammar: the custom form is Codex's, and a grammar of it
// with a rule lost, which the server answers with a 500, is found here.
func TestApplyPatchGrammar(t *testing.T) {
	spec := tools.ApplyPatch().Spec()
	if spec.Type != "function" || spec.Freeform == nil {
		t.Fatalf("apply_patch = %+v, want a function with a freeform", spec)
	}
	free := *spec.Freeform
	if err := tools.Check(free); err != nil {
		t.Error(err)
	}
	file, err := os.ReadFile("codex/apply_patch.lark")
	if err != nil {
		t.Fatal(err)
	}
	if free.Format.Definition != string(file) || !strings.Contains(free.Description, "FREEFORM") {
		t.Errorf("sent: %+v %q", free, free.Format.Definition)
	}
	lost := *free.Format
	lost.Definition = strings.Replace(lost.Definition, "eof_line: \"*** End of File\" LF\n", "", 1)
	free.Format = &lost
	if err := tools.Check(free); err == nil || !strings.HasSuffix(err.Error(), "does not define: eof_line") {
		t.Errorf("without the rule eof_line: %v", err)
	}
}
