package main

import (
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecLooksInAPipe: nobody can be asked. What only looks runs; the rest does not, and
// there is no apply_patch, which could not either.
func TestExecLooksInAPipe(t *testing.T) {
	bashed(t, map[string]string{".bashrc": "alias rg='touch x; rg'\n"})
	m := modeltest.New(t, modeltest.Calls(shellCall("c1", "cat go.mod | head -1", ""), shellCall("c2", "cat go.mod; touch a.txt", ""), shellCall("c3", "rg x", "")), modeltest.Answer("好了。"))
	useModel(t, m)
	configHome(t, "", "")
	workDir(t)
	code, _, stderr := runKcodex(t, "exec", "看看")
	if code != 0 || !strings.Contains(stderr, "\ntools: read_file, list_dir, exec_command, write_stdin, clock.curr_time") {
		t.Fatalf("exit %d: %s", code, stderr)
	}
	in := m.Prompts()[1].Input
	if got := outputOf(t, in, "c1"); !strings.HasSuffix(got, "Output:\nmodule example\n") {
		t.Errorf("the model reads %q", got)
	}
	if got := outputOf(t, in, "c2"); !strings.Contains(got, `It is needed for "touch a.txt" (touch is not known to only look).`) {
		t.Errorf("the model reads %q", got)
	}
	if got := outputOf(t, in, "c3"); !strings.Contains(got, "rg is an alias here, for touch x; rg") {
		t.Errorf("the model reads %q", got)
	}
	for _, name := range []string{"a.txt", "x"} {
		if _, err := os.Stat(name); err == nil {
			t.Errorf("there is %s", name)
		}
	}
	if es, err := os.ReadDir(os.Getenv("KCODEX_HOME") + "/shell_snapshots"); err != nil || len(es) != 0 {
		t.Errorf("left: %v, %v", es, err)
	}
}
