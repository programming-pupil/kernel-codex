package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecApplyPatch: a patch changes the file, and is shown by the files
// it is about, not as the JSON it came in. Lesson 55.
func TestExecApplyPatch(t *testing.T) {
	m := modeltest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "apply_patch",
			`{"input":"*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two\n*** Add File: b.txt\n+new\n*** End Patch"}`)),
		modeltest.Answer("改好了。"))
	useModel(t, m)
	workDir(t)
	if err := os.WriteFile("a.txt", []byte("one\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "改一下"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if want := "tool\napply_patch M a.txt, A b.txt\n"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
	if data, _ := os.ReadFile("a.txt"); string(data) != "two\n" {
		t.Errorf("a.txt is %q", data)
	}
}
