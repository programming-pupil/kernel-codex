package main

import (
	"bytes"
	"encoding/json"
	"os"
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

// TestExecWriting: while the model writes a long patch, exec says which
// file it has got to; then the call, as ever. Lesson 56.
func TestExecWriting(t *testing.T) {
	const text = "*** Begin Patch\n*** Add File: a.txt\n+a\n*** Add File: b.txt\n+b\n*** End Patch\n"
	m := modeltest.New(t, modeltest.Written(modeltest.CustomCall("call_1", "apply_patch", text), 5), modeltest.Answer("好了。"))
	useModel(t, m)
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "-m", "gpt-6-luna", "写两个文件"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if want := "writing apply_patch: A a.txt\nwriting apply_patch: A b.txt\ntool\napply_patch A a.txt, A b.txt\n succeeded in "; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
	if data, _ := os.ReadFile("b.txt"); string(data) != "b\n" {
		t.Errorf("b.txt is %q", data)
	}
}
