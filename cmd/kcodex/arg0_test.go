//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/programming-pupil/kernel-codex/codexapi/apitest"
	"github.com/programming-pupil/kernel-codex/model/modeltest"
)

const patchA = "*** Begin Patch\n*** Update File: a.txt\n@@\n-one\n+two\n*** End Patch\n"

func TestApplyPatchCommand(t *testing.T) {
	for _, tt := range []struct {
		name           string
		args           []string
		stdin          string
		code           int
		stdout, stderr string
		text           string // a.txt after it
	}{
		{"an argument", []string{patchA}, "", 0, "Success. Updated the following files:\nM a.txt\n", "", "two\n"},
		{"stdin", nil, patchA, 0, "Success. Updated the following files:\nM a.txt\n", "", "two\n"},
		{"it does not fit", []string{strings.Replace(patchA, "one", "1", 1)}, "", 1, "",
			"apply_patch verification failed: Failed to find expected lines in a.txt:\n1\nNo files were changed\n", "one\n"},
		{"nothing", nil, "\n", 2, "", patchUsage, "one\n"},
		{"two arguments", []string{patchA, patchA}, "", 2, "", patchUsage, "one\n"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			if err := os.WriteFile("a.txt", []byte("one\n"), 0o666); err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			if code := runApplyPatch(tt.args, strings.NewReader(tt.stdin), &stdout, &stderr); code != tt.code {
				t.Errorf("exit code %d, want %d", code, tt.code)
			}
			if stdout.String() != tt.stdout || stderr.String() != tt.stderr {
				t.Errorf("stdout %q, stderr %q, want %q, %q", stdout.String(), stderr.String(), tt.stdout, tt.stderr)
			}
			if data, _ := os.ReadFile("a.txt"); string(data) != tt.text {
				t.Errorf("a.txt is %q, want %q", data, tt.text)
			}
		})
	}
}

func TestLinkCommands(t *testing.T) {
	home := t.TempDir()
	program := func(name string) string {
		path := filepath.Join(home, name)
		if err := os.WriteFile(path, nil, 0o777); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(exe string) string {
		dir, err := linkCommands(home, exe)
		if err != nil {
			t.Fatal(err)
		}
		return dir
	}
	v1, v2 := program("kcodex-1"), program("kcodex-2")
	d1, d2 := link(v1), link(v2)
	if d1 == d2 || link(v1) != d1 {
		t.Errorf("directories %s and %s, want one for each program, and the same every time", d1, d2)
	}
	for _, name := range patchNames {
		if to, err := os.Readlink(filepath.Join(d1, name)); err != nil || to != v1 {
			t.Errorf("%s leads to %q (%v), want %s", name, to, err, v1)
		}
	}
	if info, err := os.Stat(d1); err != nil || info.Mode().Perm() != 0o700 {
		t.Errorf("the directory: %v, %v, want 0700", info.Mode(), err)
	}

	// Someone put something else in its place; a program that is gone.
	if err := errors.Join(os.Remove(filepath.Join(d2, "apply_patch")), os.WriteFile(filepath.Join(d2, "apply_patch"), nil, 0o777), os.Remove(v1)); err != nil {
		t.Fatal(err)
	}
	link(v2)
	if to, err := os.Readlink(filepath.Join(d2, "apply_patch")); err != nil || to != v2 {
		t.Errorf("apply_patch leads to %q (%v), want %s", to, err, v2)
	}
	if _, err := os.Stat(d1); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("%s: %v, want it removed with its program", d1, err)
	}
}

// The whole way: the model calls exec_command, whose shell finds
// apply_patch in its PATH. That is kcodex, started a second time under
// another name.
func TestExecApplyPatchInTheShell(t *testing.T) {
	args, _ := json.Marshal(map[string]string{"cmd": "apply_patch <<'EOF'\n" + patchA + "EOF\ncat a.txt"})
	api := apitest.New(t,
		modeltest.Calls(modeltest.Call("call_1", "exec_command", string(args))),
		modeltest.Answer("改好了。"))
	cmd := kcodex(t, &fakeAPI{URL: strings.TrimSuffix(api.URL(), "/v1")}, "exec", "-yolo", "改一下")
	home := t.TempDir() // the shell's: not the user's startup files
	cmd.Env = append(cmd.Env, "HOME="+home, "ZDOTDIR="+home, "SHELL=/bin/sh")
	if err := os.WriteFile(filepath.Join(cmd.Dir, "a.txt"), []byte("one\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	input := api.Prompts()[1].Input
	want := "\nOutput:\nSuccess. Updated the following files:\nM a.txt\ntwo\n"
	if got := input[len(input)-1].Output; !strings.HasSuffix(got, want) {
		t.Errorf("the model read %q, want it to end with %q", got, want)
	}
}
