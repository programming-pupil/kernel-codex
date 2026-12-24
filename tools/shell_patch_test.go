//go:build unix

package tools_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/tools"
	"github.com/programming-pupil/kernel-codex/turndiff"
)

// Lesson 57: a patch in a command line is applied by exec_command itself,
// and is in the turn's diff; whatever it is not sure of, the shell runs.
func TestExecCommandTakesPatches(t *testing.T) {
	const patch = "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+one > two\n*** End Patch\n"
	for _, tt := range []struct {
		name, cmd, workdir string
		answer             string // the start of it
		files              string // what the turn changed
		ran                int    // the commands a shell got
	}{
		{"a heredoc", "apply_patch <<'EOF'\n" + patch + "EOF\n", "",
			"Success. Updated the following files:\nM a.txt\n", "[M a.txt +1 -1]", 0},
		{"after a cd", "cd sub && apply_patch <<'EOF'\n" + patch + "EOF\n", "",
			"Success. Updated the following files:\nM a.txt\n", "[M sub/a.txt +1 -1]", 0},
		{"with a workdir", "cd .. && apply_patch <<'EOF'\n" + patch + "EOF\n", "sub",
			"Success. Updated the following files:\nM a.txt\n", "[M a.txt +1 -1]", 0},
		{"that does not fit", "apply_patch <<'EOF'\n" + strings.Replace(patch, "-one", "-1", 1) + "EOF\n", "",
			"error: apply_patch verification failed: Failed to find expected lines in a.txt:\n1\n", "[]", 0},
		{"with no apply_patch", patch, "",
			"error: this is a patch, not a command: nothing was run.", "[]", 0},

		{"cd to nowhere", "cd no && apply_patch <<'EOF'\n" + patch + "EOF\n", "",
			"Chunk ID: ", "[]", 1},
		{"with more to do", "apply_patch <<'EOF' && echo done\n" + patch + "EOF\n", "",
			"Chunk ID: ", "[]", 1},
		{"not a patch", "echo one > a.txt", "", "Chunk ID: ", "[]", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, ctx, dir := execTurn(t)
			for _, name := range []string{"a.txt", "sub/a.txt"} {
				path := filepath.Join(dir, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("one\n"), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			var last turndiff.Diff
			turn := tools.TurnOf(ctx)
			turn.Diff = turndiff.New(dir, func(d turndiff.Diff) { last = d })
			ctx = tools.WithTurn(ctx, turn)
			args, _ := json.Marshal(map[string]string{"cmd": tt.cmd, "workdir": tt.workdir})
			out, _ := r.RunCall(ctx, call("exec_command", string(args)))
			if !strings.HasPrefix(out, tt.answer) {
				t.Errorf("answer %q, want it to start with %q", out, tt.answer)
			}
			if got := fmt.Sprint(last.Files); got != tt.files {
				t.Errorf("the turn changed %s, want %s", got, tt.files)
			}
			// How many commands ran is told with the next change.
			if _, err := turn.Diff.Patch(ctx, dir, "*** Begin Patch\n*** Add File: b.txt\n+b\n*** End Patch"); err != nil {
				t.Fatal(err)
			}
			if last.Commands != tt.ran {
				t.Errorf("%d commands ran, want %d", last.Commands, tt.ran)
			}
			if _, err := os.Stat(filepath.Join(dir, "two")); err == nil {
				t.Error("the shell got the patch: it wrote a file named two")
			}
		})
	}
}

// Stopped before it began, such a call says what apply_patch says.
func TestExecCommandPatchStopped(t *testing.T) {
	r, ctx, dir := execTurn(t)
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"apply_patch <<'EOF'\n*** Begin Patch\n*** Add File: x\n+x\n*** End Patch\nEOF"}`))
	if want := "aborted by user\nNo files were changed"; !strings.HasSuffix(out, want) {
		t.Errorf("answer %q, want it to end with %q", out, want)
	}
	if _, err := os.Stat(filepath.Join(dir, "x")); err == nil {
		t.Error("x is there")
	}
}

// Lesson 57: what a command did to a file it names is told as the command
// ends; if it runs on, as the turn ends.
func TestExecCommandNamedFiles(t *testing.T) {
	r, ctx, dir := execTurn(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("one\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	var told []string
	turn := tools.TurnOf(ctx)
	turn.Diff = turndiff.New(dir, func(d turndiff.Diff) { told = append(told, fmt.Sprint(d.Files)) })
	ctx = tools.WithTurn(ctx, turn)

	r.RunCall(ctx, call("exec_command", `{"cmd":"sed s/one/two/ a.txt > t && mv t a.txt"}`))
	if got, want := strings.Join(told, " "), "[M a.txt +1 -1]"; got != want {
		t.Fatalf("after sed: %s, want %s", got, want)
	}

	out, _ := r.RunCall(ctx, call("exec_command", `{"cmd":"read n; echo \"$n\" > log.txt","tty":true,"yield_time_ms":250}`))
	if !strings.Contains(out, "session ID 1001") {
		t.Fatalf("the command is not waiting for its line: %s", out)
	}
	if len(told) != 1 {
		t.Errorf("told %v, with nothing new", told)
	}
	if out, _ := r.RunCall(ctx, call("write_stdin", `{"session_id":1001,"chars":"three\n","yield_time_ms":5000}`)); !strings.Contains(out, "exited with code 0") {
		t.Fatalf("the command did not end: %s", out)
	}
	turn.Diff.Finish()
	if got, want := told[len(told)-1], "[M a.txt +1 -1 A log.txt +1 -0]"; got != want {
		t.Errorf("at the end: %s, want %s", got, want)
	}
}
