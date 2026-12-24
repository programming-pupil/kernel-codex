//go:build unix

package main

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/internal/gittest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/turndiff"
)

// Lesson 57: kcodex exec says what the turn changed.

func patchCall(id, body string) modeltest.Reply {
	return modeltest.Calls(modeltest.Call(id, "apply_patch",
		fmt.Sprintf(`{"input":%q}`, "*** Begin Patch\n"+body+"\n*** End Patch")))
}

// TestExecDiff: told once, as the turn ends, however many patches it took;
// not the user's own changes; and -diff FILE takes the turn back.
func TestExecDiff(t *testing.T) {
	useModel(t, modeltest.New(t,
		patchCall("c1", "*** Update File: a.txt\n@@\n-one\n+ONE"),
		patchCall("c2", "*** Update File: a.txt\n@@\n-two\n+TWO\n*** Add File: b.txt\n+new"),
		modeltest.Answer("改好了。")))
	workDir(t)
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("a.txt", "one\ntwo\n3\n4\n5\n6\n7\n8\n")
	gittest.Commit(t, dir)
	const mine = "one\ntwo\n3\n4\n5\n6\n7\n8, my own\n"
	write("a.txt", mine)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "-diff", "turn.diff", "改一下"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `changed
M a.txt +2 -2
A b.txt +1 -0
diff --git a/a.txt b/a.txt
index %s 100644
--- a/a.txt
+++ b/a.txt
@@ -1,5 +1,5 @@
-one
-two
+ONE
+TWO
 3
 4
 5
diff --git a/b.txt b/b.txt
new file mode 100644
index 0000000000000000000000000000000000000000..3e757656cf36eca53338e520d134963a44f793f8
--- /dev/null
+++ b/b.txt
@@ -0,0 +1 @@
+new
`
	_, rest, _ := strings.Cut(stderr.String(), "\nindex ")
	ids, _, _ := strings.Cut(rest, " ")
	want = fmt.Sprintf(want, ids)
	if !strings.Contains(stderr.String(), want) || strings.Count(stderr.String(), "diff --git") != 2 {
		t.Errorf("stderr is missing, or has not once:\n%s\nit is:\n%s", want, stderr.String())
	}
	gittest.Run(t, dir, "apply", "-R", "turn.diff")
	if data, _ := os.ReadFile("a.txt"); string(data) != mine {
		t.Errorf("taken back, a.txt is %q", data)
	}
	if _, err := os.Stat("b.txt"); err == nil {
		t.Error("taken back, b.txt is there")
	}
}

// A long diff is not printed: the answer would be gone from the screen.
// What the diff does not have is said.
func TestExecLongDiff(t *testing.T) {
	useModel(t, modeltest.New(t,
		patchCall("c1", "*** Add File: long.txt"+strings.Repeat("\n+x", 80)),
		modeltest.Calls(modeltest.Call("c2", "exec_command", `{"cmd":"true"}`)),
		modeltest.Answer("写好了。")))
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "写"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `changed
A long.txt +80 -0
note: A command ran too. If it changed other files, the diff does not have them.
the diff has 86 lines: -diff FILE writes it to a file
`
	if !strings.Contains(stderr.String(), want) || strings.Contains(stderr.String(), "diff --git") {
		t.Errorf("stderr is missing %q, or has the diff:\n%s", want, stderr.String())
	}
}

// The lines above a file's first @@ are its names: "--- a/x" is no line
// that went. In a file's own lines, one that starts with "-- " is.
func TestDiffColors(t *testing.T) {
	var out bytes.Buffer
	p := &execPrinter{w: &out, color: true, diff: turndiff.Diff{Files: []turndiff.File{{Status: "M", Path: "x", Added: 1, Deleted: 1}},
		Text: "diff --git a/x b/x\nindex 1..2 100644\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n--- old\n+new\n"}}
	p.changes("")
	want := "\x1b[3;35mchanged\x1b[0m\n\x1b[1mM x +1 -1\x1b[0m\n" +
		"\x1b[1mdiff --git a/x b/x\x1b[0m\n\x1b[2mindex 1..2 100644\x1b[0m\n\x1b[2m--- a/x\x1b[0m\n\x1b[2m+++ b/x\x1b[0m\n" +
		"\x1b[36m@@ -1 +1 @@\x1b[0m\n\x1b[31m--- old\x1b[0m\n\x1b[32m+new\x1b[0m\n"
	if got := out.String(); got != want {
		t.Errorf("printed\n%q, want\n%q", got, want)
	}
}

// A patch the model puts in a command is one of the turn's all the same.
func TestExecShellPatch(t *testing.T) {
	useModel(t, modeltest.New(t,
		modeltest.Calls(modeltest.Call("c1", "exec_command",
			fmt.Sprintf(`{"cmd":%q}`, "apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: b.txt\n+new\n*** End Patch\nEOF\n"))),
		modeltest.Answer("写好了。")))
	workDir(t)
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "写"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if want := "changed\nA b.txt +1 -0\ndiff --git"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
}

// A patch with a command after it is the shell's to run; the diff has what
// it changed all the same, for its line names the file. So with sed.
func TestExecNamedFiles(t *testing.T) {
	t.Setenv("KCODEX_TEST_MAIN", "1") // the commands' apply_patch is this program: be kcodex then
	useModel(t, modeltest.New(t,
		modeltest.Calls(modeltest.Call("c1", "exec_command",
			fmt.Sprintf(`{"cmd":%q}`, "apply_patch <<'EOF'\n*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two\n*** End Patch\nEOF\ncat a.txt"))),
		modeltest.Calls(modeltest.Call("c2", "exec_command", `{"cmd":"sed s/old/new/ b.txt > t && mv t b.txt"}`)),
		modeltest.Answer("改好了。")))
	workDir(t)
	for name, text := range map[string]string{"a.txt": "one\n", "b.txt": "old\n"} {
		if err := os.WriteFile(name, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-yolo", "改"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	want := `changed
M a.txt +1 -1
M b.txt +1 -1
note: Something other than a patch changed a.txt, b.txt: a command, or you. The diff has that too.
note: 2 commands ran too. If they changed other files, the diff does not have them.
`
	if !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
}

// Nothing changed: nothing is said, and the file of the run before does
// not stay.
func TestExecNoDiff(t *testing.T) {
	useModel(t, modeltest.New(t, modeltest.Answer("没什么要改。"), modeltest.Answer("没什么要改。")))
	workDir(t)
	if err := os.WriteFile("turn.diff", []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "-diff", "turn.diff", "看看"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code = %d, stderr: %s", code, stderr.String())
	}
	if data, err := os.ReadFile("turn.diff"); err != nil || len(data) != 0 {
		t.Errorf("turn.diff is %q, %v; want it empty", data, err)
	}
	if strings.Contains(stderr.String(), "changed") {
		t.Errorf("stderr says something changed:\n%s", stderr.String())
	}
	// The answer is worth more than the file: it comes out all the same.
	stdout.Reset()
	if code := run([]string{"exec", "-diff", "no/such/dir", "看看"}, &stdout, &stderr); code != 1 || stdout.String() != "没什么要改。\n" {
		t.Errorf("exit code = %d, stdout %q; want 1, and the answer", code, stdout.String())
	}
}
