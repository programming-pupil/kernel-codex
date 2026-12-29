package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
	"github.com/programming-pupil/kernel-codex/rollout"
)

// Lesson 40: kcodex exec suspends the turn on SIGTERM; exec resume, with
// no prompt, goes on with it.

// suspendedExec runs kcodex exec as a process of its own, and sends it
// SIGTERM in the middle of its turn: the model has had go.mod read, and
// its second reply has not begun. It checks what a shell sees: exit 75,
// and how to go on. The note is left once the session's file is closed:
// the moment it shows, the writer lock is free. It returns exec's home,
// the session's id and its file.
func suspendedExec(t *testing.T) (home, id, path string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	g := modeltest.NewGate()
	api := apitest.New(t,
		modeltest.Items(modeltest.Message("commentary", "我先看看 go.mod。"),
			modeltest.Call("call_1", "read_file", `{"path":"go.mod"}`)),
		modeltest.Answer("要求 Go 1.25。").Hold(0, g)) // the second request never gets an answer
	cmd, home := kcodexAt(t, api.URL(), "exec", "要求哪个 Go 版本？")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	g.Wait(t)
	path = waitForCall(t, home)
	id = rollout.IDFromPath(path)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}

	note := filepath.Join(home, rollout.SuspendedSubDir, id+".json")
	locks := rollout.LockDir(filepath.Join(home, rollout.SubDir))
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, err := os.Stat(note); err == nil {
			l, err := rollout.Lock(locks, id)
			if err != nil {
				t.Fatalf("the note is there, and the lock: %v", err)
			}
			l.Release()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("no note of the turn suspended")
		}
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != exitSuspended {
		t.Fatalf("exec: %v, want exit 75; stderr:\n%s", err, stderr.String())
	}
	if want := "turn 1 suspended: kcodex exec resume " + id + " goes on with it"; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr does not say %q:\n%s", want, stderr.String())
	}
	if n, aborted := openTurns(t, path, "1"); n != 1 || aborted || lastTurn(t, path) != "function_call_output " {
		t.Errorf("file: turn 1 started %d times, aborted %v, last line %s; want the turn left open after go.mod's output",
			n, aborted, lastTurn(t, path))
	}
	return home, id, path
}

// resumeIn runs kcodex exec resume in this process, in home, with args.
func resumeIn(t *testing.T, home string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	t.Setenv("KCODEX_HOME", home)
	saved := systemConfigFile
	systemConfigFile = filepath.Join(t.TempDir(), "system.toml")
	t.Cleanup(func() { systemConfigFile = saved })
	var out, errs bytes.Buffer
	code = run(append([]string{"exec", "resume"}, args...), &out, &errs)
	return code, out.String(), errs.String()
}

// openTurns counts the task_started of turn in the file at path, and
// says whether it has a turn_aborted.
func openTurns(t *testing.T, path, turn string) (started int, aborted bool) {
	t.Helper()
	for _, l := range readLines(t, path) {
		var p struct {
			Type   string `json:"type"`
			TurnID string `json:"turn_id"`
		}
		_ = json.Unmarshal(l.Payload, &p)
		switch {
		case p.Type == "task_started" && p.TurnID == turn:
			started++
		case p.Type == "turn_aborted":
			aborted = true
		}
	}
	return started, aborted
}

// TestExecSuspend: exec resume, with no prompt, goes on with the turn
// suspended, where it stopped: its request carries what the turn did,
// go.mod read, and nothing new; it is turn 1 again, and ends. The note
// is gone: once more, with no prompt, there is nothing to go on with.
func TestExecSuspend(t *testing.T) {
	home, id, path := suspendedExec(t)
	m := modeltest.New(t, modeltest.Answer("要求 Go 1.25。"))
	useModel(t, m)
	code, stdout, stderr := resumeIn(t, home, id)
	if code != 0 || stdout != "要求 Go 1.25。\n" || !strings.Contains(stderr, "turn 1, suspended, goes on") {
		t.Fatalf("exec resume %s: exit %d, stdout %q, stderr:\n%s", id, code, stdout, stderr)
	}
	in := m.Prompts()[0].Input
	var got []string
	for _, it := range in {
		s := it.Type
		if it.Role == "user" {
			s += " " + it.Content[0].Text
		}
		if it.Type == "function_call_output" {
			s += " " + strings.SplitN(it.Output, "\n", 2)[0]
		}
		got = append(got, s)
	}
	want := []string{"message", "additional_tools", "message 要求哪个 Go 版本？", "message", "function_call", "function_call_output module example"}
	if len(got) < len(want) || !slices.Equal(got[len(got)-len(want):], want) {
		t.Errorf("the request going on: %q; want it to end with %q", got, want)
	}
	if n, aborted := openTurns(t, path, "1"); n != 2 || aborted || lastTurn(t, path) != "task_complete 1" {
		t.Errorf("file: turn 1 started %d times, aborted %v, ends with %s; want 2, no, task_complete 1", n, aborted, lastTurn(t, path))
	}
	if _, err := os.Stat(filepath.Join(home, rollout.SuspendedSubDir, id+".json")); !os.IsNotExist(err) {
		t.Errorf("the note is still there: %v", err)
	}
	if code, _, stderr := resumeIn(t, home, id); code != 2 || !strings.Contains(stderr, "no prompt") {
		t.Errorf("exec resume %s again: exit %d, stderr %q; want 2, no prompt", id, code, firstLine(stderr))
	}
}

// TestExecSuspendPrompted: exec resume with a prompt starts a new turn,
// and says the suspended one stays unfinished; the note is taken. A note
// put back for turn 1 is out of date then: the file has gone on.
func TestExecSuspendPrompted(t *testing.T) {
	home, id, path := suspendedExec(t)
	useModel(t, modeltest.New(t, modeltest.Answer("Go 1.25。")))
	code, _, stderr := resumeIn(t, home, id, "简短点")
	if code != 0 || !strings.Contains(stderr, "turn 1 was suspended: the prompt starts a new turn instead") {
		t.Fatalf("exec resume %s 简短点: exit %d, stderr:\n%s", id, code, stderr)
	}
	if lastTurn(t, path) != "task_complete 2" {
		t.Errorf("the file ends with %s, want task_complete 2", lastTurn(t, path))
	}
	dir := filepath.Join(home, rollout.SuspendedSubDir)
	if err := rollout.SaveSuspended(dir, rollout.Suspended{ThreadID: id, TurnID: "1"}); err != nil {
		t.Fatal(err)
	}
	code, _, stderr = resumeIn(t, home, id)
	if code != 2 || !strings.Contains(stderr, "turn 1 was suspended, but the session has gone on since") {
		t.Errorf("exec resume %s, note out of date: exit %d, stderr:\n%s", id, code, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, id+".json")); !os.IsNotExist(err) {
		t.Errorf("the note is still there: %v", err)
	}
}

// TestExecSuspendEphemeral: with -ephemeral there is no file to go on
// from: SIGTERM stops the turn, as Ctrl+C does, and says why.
func TestExecSuspendEphemeral(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	g := modeltest.NewGate()
	api := apitest.New(t, modeltest.Answer("好。").Hold(0, g))
	cmd, _ := kcodexAt(t, api.URL(), "exec", "-ephemeral", "你好")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	g.Wait(t)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	var exit *exec.ExitError
	if err := cmd.Wait(); !errors.As(err, &exit) || exit.ExitCode() != 1 ||
		!strings.Contains(stderr.String(), "turn interrupted") || !strings.Contains(stderr.String(), "could not be suspended") {
		t.Fatalf("exec -ephemeral: %v, want exit 1, interrupted and why; stderr:\n%s", err, stderr.String())
	}
}
