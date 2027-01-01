//go:build unix

package main

import (
	"bytes"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// Lesson 74: kcodex as a process, and the ones it starts for scripts.

const (
	stuck  = `text("at it"); /^(?=(a+)+$)/.test("a".repeat(60) + "b")`
	wildly = `let o = {}; for (let i = 0; i < 6e4; i++) o = new Proxy(o, {}); o.x = 1`
)

// hosts are the processes of scripts whose parent is pid.
func hosts(t *testing.T, pid int) []int {
	t.Helper()
	out, err := exec.Command("ps", "-A", "-o", "pid=,ppid=,args=").Output()
	if err != nil {
		t.Fatal(err)
	}
	var pids []int
	for line := range strings.Lines(string(out)) { // a bufio.Scanner stops at one of more than 64 KB, and there are such commands
		f := strings.Fields(line)
		if len(f) == 4 && f[1] == strconv.Itoa(pid) && f[3] == "kcodex-script-host" {
			n, _ := strconv.Atoi(f[0])
			pids = append(pids, n)
		}
	}
	return pids
}

// TestExecScriptProcess: a script that breaks its engine is not the end of
// kcodex, which says what happened, and answers.
func TestExecScriptProcess(t *testing.T) {
	s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", wildly)), modeltest.Answer("换个写法。"))
	cmd := kcodex(t, &fakeAPI{URL: strings.TrimSuffix(s.URL(), "/v1")}, "exec", "-m", "gpt-5.5", "-enable", "code_mode", "试试")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if code := exitCode(t, cmd.Run()); code != 0 || stdout.String() != "换个写法。\n" {
		t.Errorf("exit status %d, %q", code, stdout.String())
	}
	if want := "the process of the script died: stack overflow."; !strings.Contains(stderr.String(), want) {
		t.Errorf("stderr is missing %q:\n%s", want, stderr.String())
	}
}

// TestExecNobodyLeft: however kcodex ends, no process of a script is left,
// though nothing stops the script itself.
func TestExecNobodyLeft(t *testing.T) {
	for name, sig := range map[string]syscall.Signal{"interrupted": syscall.SIGINT, "killed": syscall.SIGKILL} {
		t.Run(name, func(t *testing.T) {
			s := apitest.New(t, modeltest.Calls(modeltest.CustomCall("call_1", "exec", stuck)))
			cmd := kcodex(t, &fakeAPI{URL: strings.TrimSuffix(s.URL(), "/v1")}, "exec", "-m", "gpt-5.5", "-enable", "code_mode", "试试")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			var started []int
			for end := time.Now().Add(10 * time.Second); len(started) == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(end) {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
					t.Fatalf("no script was started:\n%s", stderr.String())
				}
				if len(s.Requests()) > 0 { // before, it is the one that New tries
					started = hosts(t, cmd.Process.Pid)
				}
			}
			_ = cmd.Process.Signal(sig)
			_ = cmd.Wait()
			for end := time.Now().Add(3 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				left := 0
				for _, h := range started {
					if syscall.Kill(h, 0) == nil {
						left++
					}
				}
				if left == 0 {
					break
				}
				if time.Now().After(end) {
					t.Fatalf("%d processes of scripts are there still", left)
				}
			}
			if sig == syscall.SIGINT && !strings.Contains(stderr.String(), "\nturn interrupted\ncost: ") {
				t.Errorf("stderr:\n%s", stderr.String())
			}
		})
	}
}
