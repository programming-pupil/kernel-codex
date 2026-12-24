package tools

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi"
	"github.com/programming-pupil/kernel-codex/patch"
)

// ApplyPatch is apply_patch: the model changes files with a patch in
// Codex's format (package patch), relative paths taken from the turn's
// directory. Lesson 55.
//
// Absolute paths, and ones that lead out of the directory, are taken too:
// like exec_command, the tool may do what the program may. Give it to a
// model only where that is what you want.
//
// A call runs alone, as Codex's do: another command may read the files a
// patch is about to replace. When the turn is stopped, a call finishes
// itself (Lesson 49), for only it knows whether files were changed. Codex
// does not wait for it, and the model reads "aborted by user" of a patch
// that may be applied.
func ApplyPatch() Tool { return FinishOnCancel(applyPatch{}) }

// The description is a shorter one than Codex had for apply_patch as a
// function (core/src/tool_apply_patch.rs, until May 2026; about 700
// tokens). Today's Codex gives the patch as a freeform tool, with a
// grammar in place of a description.
var applyPatchSpec = codexapi.FunctionTool("apply_patch",
	`Edits files with a patch: a diff that finds its place by the lines around a change, not by line numbers. Paths are relative to the working directory. The whole patch is applied, or none of it.

*** Begin Patch
*** Update File: src/app.py
*** Move to: src/main.py
@@ def greet():
     name = "you"
-    print("Hi")
+    print("Hello, world!")
     return name
*** Add File: hello.txt
+Hello world
*** Delete File: obsolete.txt
*** End Patch

- Under *** Update File, every line starts with a space (it stays), "-" (it goes) or "+" (it comes). Copy the lines that stay or go exactly as they are in the file.
- Show 3 lines above and below each change. If those are in the file more than once, name the class or function they are in with @@ and its line; several @@ lines, one below the other, narrow it down further.
- Write the changes to a file from the top of the file down, all under one header. *** End of File after a change says that it is the end of the file.
- *** Move to, right below the header, gives the file a new name. It is optional.
- Every line of a file you add starts with "+".`,
	json.RawMessage(`{"type":"object","properties":{"input":{"type":"string",`+
		`"description":"The patch, from *** Begin Patch to *** End Patch."}},"required":["input"],"additionalProperties":false}`))

type applyPatch struct{}

func (applyPatch) Spec() codexapi.Tool { return applyPatchSpec }

func (applyPatch) Handle(ctx context.Context, call Call) (string, error) {
	start := time.Now()
	var args struct {
		Input string `json:"input"`
	}
	if err := decodeArguments(call.Arguments, &args); err != nil {
		return "", err
	}
	out, err := patch.Run(ctx, call.Turn.Cwd, args.Input)
	if ctx.Err() != nil && errors.Is(err, ctx.Err()) { // stopped before any file was changed
		return stopped(time.Since(start), 0) + "\nNo files were changed", nil
	}
	return out, err
}
