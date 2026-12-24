package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

// TestExecFailedAsTheRunnerSays: exec says a call failed when the runner
// says so, not when the output starts with "error:": a log file read out
// may, and the read succeeded. Lesson 49.
func TestExecFailedAsTheRunnerSays(t *testing.T) {
	read := func(callID, path string) modeltest.Reply {
		return modeltest.Calls(modeltest.Call(callID, "read_file", `{"path":"`+path+`"}`))
	}
	m := modeltest.New(t, read("call_1", "app.log"), read("call_2", "old.log"), modeltest.Answer("磁盘满了。"))
	useModel(t, m)
	workDir(t)
	if err := os.WriteFile("app.log", []byte("error: disk full at 03:12\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if code := run([]string{"exec", "app.log 说了什么？"}, &stdout, &stderr); code != 0 {
		t.Fatalf("exit code %d; stderr: %s", code, stderr.String())
	}
	for _, s := range []string{
		"read_file {\"path\":\"app.log\"}\n succeeded in ", "error: disk full at 03:12\n",
		"read_file {\"path\":\"old.log\"}\n failed in ", "error: openat old.log: no such file or directory\n",
	} {
		if !strings.Contains(stderr.String(), s) {
			t.Errorf("stderr is missing %q:\n%s", s, stderr.String())
		}
	}
}
