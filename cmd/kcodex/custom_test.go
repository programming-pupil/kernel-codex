package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecPrinterCustom: a custom call's input is text of many lines. A
// patch shows as the files it is about; another tool's, as its first
// line. Lesson 56.
func TestExecPrinterCustom(t *testing.T) {
	const text = "*** Begin Patch\n*** Update File: a.txt\n@@\n-a\n+b\n*** Delete File: b.txt\n*** End Patch\n"
	js, err := json.Marshal(map[string]string{"input": text})
	if err != nil {
		t.Fatal(err)
	}
	custom := arguments(modeltest.CustomCall("call_1", "apply_patch", text))
	if fn := arguments(modeltest.Call("call_1", "apply_patch", string(js))); custom != fn || !strings.Contains(custom, "a.txt") ||
		!strings.Contains(custom, "b.txt") || strings.Contains(custom, "\n") {
		t.Errorf("a patch shows as %q, as a function's %q", custom, fn)
	}
	for text, want := range map[string]string{"print(1)\nprint(2)\n": "print(1) …", "print(1)\n": "print(1)",
		"*** Begin Patch\n*** Update": "*** Begin Patch …"} {
		if got := arguments(modeltest.CustomCall("call_1", "apply_patch", text)); got != want {
			t.Errorf("%q shows as %q, want %q", text, got, want)
		}
	}
}
